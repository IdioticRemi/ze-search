// Command dev runs a throwaway local ze-search stack: a SearXNG stub serving
// the provider fixtures, the API on a loopback port with a fresh data dir,
// and Vite proxied to that API. It never talks to a real SearXNG instance,
// and parallel worktrees get their own ports instead of sharing :8080.
//
//	vp run dev              # stub + API + UI
//	vp run dev -api-only    # stub + API
//	vp run dev -setup       # walk the first-run wizard
//	vp run dev -auth key    # key mode (loopback HTTP, throwaway ZE_SECRET_KEY)
//
// Stopping this process (Ctrl-C, closing its terminal, killing its parent or
// its PID; on Unix not with SIGKILL) stops the whole stack and deletes the
// data dir.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const fixtures = "internal/providers/searxng/testdata"

type options struct {
	setup   bool
	auth    string
	apiOnly bool
	bin     string
	json    bool
}

func main() {
	opts, err := parseArgs(os.Args[1:], os.Stderr)
	if err != nil {
		os.Exit(2)
	}
	if err := run(opts); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

// parseArgs accepts both `vp run dev -setup` and `vp run dev -- -setup`: vp
// forwards a literal `--`, which would otherwise end flag parsing silently.
func parseArgs(args []string, out io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.BoolVar(&o.setup, "setup", false, "walk the first-run setup wizard instead of skipping it")
	fs.StringVar(&o.auth, "auth", "none", "ZE_AUTH for the server (none or key); empty lets the setup wizard ask")
	fs.BoolVar(&o.apiOnly, "api-only", false, "don't start Vite")
	fs.StringVar(&o.bin, "bin", "", "run this prebuilt server binary (UI embedded) instead of building one; implies -api-only")
	fs.BoolVar(&o.json, "json", false, "for test harnesses: print one JSON ready line on stdout, logs on stderr, stop when stdin closes")
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.bin != "" {
		o.apiOnly = true
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected arguments %q", fs.Args())
		fmt.Fprintln(out, "dev:", err)
		return o, err
	}
	return o, nil
}

func run(opts options) (err error) {
	if _, err := os.Stat("go.mod"); err != nil {
		return errors.New("run from the repository root (vp run dev)")
	}
	if err := killChildrenOnExit(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Being stopped is a clean exit, in any phase. A console Ctrl-C also
	// reaches the children (and `go build`), so a child may fail before our
	// own signal lands: give it a moment before calling the error real. This
	// must stay registered after `defer cancel()`, or every error would vanish.
	defer func() {
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			err = nil
		}
	}()
	// `go run` and vp don't always pass a stop on, so follow our parent.
	go func() {
		<-parentGone()
		cancel()
	}()

	sweepStale()
	tmp, err := os.MkdirTemp("", tmpPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, ownerFile), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	dataDir := filepath.Join(tmp, "data")

	// In -json mode stdout carries only the ready line.
	log := io.Writer(os.Stdout)
	if opts.json {
		log = os.Stderr
		go func() {
			io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
	}

	stub, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	go http.Serve(stub, stubHandler("."))
	stubURL := "http://" + stub.Addr().String()

	// The server binary is a direct child (not `go run`) so stopping it stops
	// the real process.
	bin := opts.bin
	if bin == "" {
		bin = filepath.Join(tmp, "ze-search")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		fmt.Fprintln(log, "dev: building server…")
		if err := buildServer(ctx, bin, log); err != nil {
			return err
		}
	} else if bin, err = filepath.Abs(bin); err != nil {
		return err
	}

	// The API port is always random so a parallel stack can never answer our
	// health check. The UI prefers :5173 for a stable URL; Vite's strictPort
	// turns a lost race into an error instead of a wrong proxy.
	apiPort, err := pickPort(0)
	if err != nil {
		return err
	}
	api := fmt.Sprintf("http://127.0.0.1:%d", apiPort)
	public, webPort := api, 0
	if !opts.apiOnly {
		if webPort, err = pickPort(5173); err != nil {
			return err
		}
		public = fmt.Sprintf("http://127.0.0.1:%d", webPort)
	}
	key, err := throwawayKey()
	if err != nil {
		return err
	}

	env := serverEnv(opts, dataDir, apiPort, public, stubURL, key)
	exited := make(chan error, 2)
	var children []*child
	defer func() { stopAll(children) }()

	links := &linkScanner{w: log}
	server := exec.Command(bin)
	server.Env = cleanEnv(env)
	c, err := startChild("server", server, links, exited)
	if err != nil {
		return err
	}
	children = append(children, c)

	if err := waitHealthy(ctx, api+"/healthz", exited); err != nil {
		return err
	}

	if !opts.apiOnly {
		vite := exec.Command("vp", "run", "dev:web")
		vite.Env = append(cleanEnv(nil), "ZE_DEV_API="+api, fmt.Sprintf("ZE_DEV_WEB_PORT=%d", webPort))
		c, err := startChild("vite", vite, log, exited)
		if err != nil {
			return err
		}
		children = append(children, c)
	}

	// The link is printed before the server listens, but its pipe may lag.
	if want := expectedLink(opts); want != "" {
		links.wait(ctx, want, 5*time.Second)
	}
	if opts.json {
		ready, err := json.Marshal(readyLine{URL: api, Stub: stubURL, PID: os.Getpid(), Env: env, Links: links.found()})
		if err != nil {
			return err
		}
		fmt.Printf("%s\n", ready)
	} else {
		fmt.Printf("\ndev: ze-search is running (stop with Ctrl-C or by killing PID %d)\n", os.Getpid())
		if !opts.apiOnly {
			fmt.Printf("  UI        %s\n", public)
		}
		fmt.Printf("  API       %s\n  Stub      %s (SearXNG fixtures from %s, AI at /v1, offline fetches)\n  data dir  %s (deleted on exit)\n\n", api, stubURL, fixtures, dataDir)
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-exited:
		return err
	}
}

// readyLine is what -json prints once the server is healthy. Env is the
// server's whole ZE_* config, so a harness can run CLI commands
// (`ze-search accounts invite`) against the same throwaway data dir.
type readyLine struct {
	URL   string            `json:"url"`
	Stub  string            `json:"stub"`
	PID   int               `json:"pid"`
	Env   map[string]string `json:"env"`
	Links map[string]string `json:"links"`
}

// linkScanner copies server output through and remembers the one-time
// /claim and /setup links the server prints on first start.
type linkScanner struct {
	w     io.Writer
	mu    sync.Mutex
	buf   []byte
	links map[string]string
}

var linkRE = regexp.MustCompile(`https?://\S+/(claim|setup)#t=\S+`)

func (s *linkScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			break
		}
		if m := linkRE.FindSubmatch(s.buf[:i]); m != nil {
			if s.links == nil {
				s.links = map[string]string{}
			}
			s.links[string(m[1])] = string(m[0])
		}
		s.buf = s.buf[i+1:]
	}
	s.mu.Unlock()
	return s.w.Write(p)
}

func expectedLink(o options) string {
	switch {
	case o.setup:
		return "setup"
	case o.auth == "key":
		return "claim"
	}
	return ""
}

func (s *linkScanner) wait(ctx context.Context, name string, limit time.Duration) {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if _, ok := s.found()[name]; ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *linkScanner) found() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.links)
}

// buildServer builds like any other child, so stopping the launcher during a
// cold build also stops the compiler and linker processes under `go`.
func buildServer(ctx context.Context, bin string, log io.Writer) error {
	build := exec.Command("go", "build", "-o", bin, "./cmd/ze-search")
	build.Env = cleanEnv(nil)
	exited := make(chan error, 1)
	c, err := startChild("build", build, log, exited)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		stopAll([]*child{c})
		return ctx.Err()
	case <-c.done:
		if build.ProcessState == nil || !build.ProcessState.Success() {
			return fmt.Errorf("build failed: %w", <-exited)
		}
		return nil
	}
}

// serverEnv is the server's whole ZE_* configuration. Every address is
// loopback, including untrusted fetches (the stub answers them), so loopback
// HTTP is allowed for key mode, and the secret key is generated per run so no
// real deployment's key ever reaches a dev process.
func serverEnv(opts options, dataDir string, apiPort int, public, searxng, key string) map[string]string {
	env := map[string]string{
		"ZE_AUTH":                opts.auth,
		"ZE_DATA_DIR":            dataDir,
		"ZE_LISTEN":              fmt.Sprintf("127.0.0.1:%d", apiPort),
		"ZE_PUBLIC_URL":          public,
		"ZE_ALLOW_INSECURE_HTTP": "1",
		"ZE_SEARXNG_URL":         searxng,
		"ZE_FETCH_STUB":          searxng,
		"ZE_SECRET_KEY":          key,
	}
	if !opts.setup {
		env["ZE_SKIP_SETUP"] = "1"
	}
	return env
}

func throwawayKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

const (
	tmpPrefix = "ze-dev-"
	ownerFile = "owner.pid"
)

// sweepStale removes temp dirs left by stacks that were killed before they
// could clean up (a killed process runs no defers).
func sweepStale() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), tmpPrefix+"*"))
	for _, dir := range dirs {
		b, err := os.ReadFile(filepath.Join(dir, ownerFile))
		if err != nil {
			continue // not ours, or still being created
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 && !alive(pid) {
			_ = os.RemoveAll(dir)
		}
	}
}

// cleanEnv drops every inherited ZE_* variable (case-insensitively, as
// Windows treats names) so a shell configured for a real deployment can't
// leak into the throwaway stack, then adds set.
func cleanEnv(set map[string]string) []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "ZE_") {
			out = append(out, kv)
		}
	}
	for k, v := range set {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// pickPort returns preferred if it is free on loopback, else any free port.
// preferred 0 always picks a random free port.
func pickPort(preferred int) (int, error) {
	for _, addr := range []string{fmt.Sprintf("127.0.0.1:%d", preferred), "127.0.0.1:0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		return port, nil
	}
	return 0, errors.New("no free loopback port")
}

func waitHealthy(ctx context.Context, url string, exited <-chan error) error {
	client := &http.Client{Timeout: time.Second}
	deadline := time.After(60 * time.Second)
	for {
		if resp, err := client.Get(url); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-exited:
			return err
		case <-deadline:
			return errors.New("server did not become healthy within 60s")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func startChild(name string, cmd *exec.Cmd, stdout io.Writer, exited chan<- error) (*child, error) {
	cmd.Stdout, cmd.Stderr = stdout, os.Stderr
	if err := start(cmd); err != nil {
		return nil, fmt.Errorf("start %s: %w", name, err)
	}
	c := &child{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		close(c.done)
		if err == nil {
			err = errors.New("exited")
		}
		exited <- fmt.Errorf("%s: %w", name, err)
	}()
	return c, nil
}

// stopAll asks each child to stop, waits a grace period, then kills each
// child's whole tree, even when the child itself already exited: on Unix
// that reaps grandchildren left in its process group (Vite's node under vp),
// on Windows this process's job object does the same when it exits.
func stopAll(children []*child) {
	for _, c := range children {
		interrupt(c.cmd)
	}
	grace := make(chan struct{})
	time.AfterFunc(3*time.Second, func() { close(grace) })
	for _, c := range children {
		select {
		case <-c.done:
		case <-grace:
		}
		kill(c.cmd)
		<-c.done
	}
}
