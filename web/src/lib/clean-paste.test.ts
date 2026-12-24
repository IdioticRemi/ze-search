import { expect, test } from "vite-plus/test";
import { cleanPaste } from "./clean-paste";
import { looksSensitiveQuery } from "./sensitive";

const token = `ghp_${"F".repeat(24)}`;

// [name, pasted text, suggested search]
const errors: [string, string, string][] = [
  [
    "Python",
    `Traceback (most recent call last):
  File "/home/alice/shop/app.py", line 12, in <module>
    main()
  File "/home/alice/shop/db.py", line 40, in connect
    raise ValueError("x")
psycopg2.OperationalError: connection to server at "10.1.2.3", port 5432 failed: fe_sendauth: no password supplied`,
    "psycopg2.OperationalError: connection to server at, port 5432 failed: fe_sendauth: no password supplied",
  ],
  [
    "Python, chained and without an Error suffix",
    `Traceback (most recent call last):
  File "a.py", line 1, in <module>
KeyError: 'id'

During handling of the above exception, another exception occurred:

Traceback (most recent call last):
  File "/usr/lib/python3.12/subprocess.py", line 1209, in wait
subprocess.TimeoutExpired: Command 'git fetch' timed out after 30 seconds`,
    "subprocess.TimeoutExpired: Command 'git fetch' timed out after 30 seconds",
  ],
  [
    "Node",
    `node:internal/modules/esm/resolve:873
  throw new ERR_MODULE_NOT_FOUND(packageName, fileURLToPath(base), null);
        ^

Error [ERR_MODULE_NOT_FOUND]: Cannot find package 'left-pad' imported from /Users/Jane Doe/work/api/index.mjs
    at packageResolve (node:internal/modules/esm/resolve:873:9)
    at async file:///Users/Jane%20Doe/work/api/index.mjs:3:1

Node.js v22.11.0`,
    "Error [ERR_MODULE_NOT_FOUND]: Cannot find package 'left-pad' imported from index.mjs",
  ],
  [
    "a browser console",
    `Uncaught (in promise) TypeError: Cannot read properties of undefined (reading 'map')
    at render (https://app.internal.example/assets/index-abc.js:10:2041)`,
    "TypeError: Cannot read properties of undefined (reading 'map')",
  ],
  [
    "a trace flattened to one line",
    "TypeError: x is not a function at Object.run (/home/alice/a.js:1:2) at main (/home/alice/b.js:3:4)",
    "TypeError: x is not a function",
  ],
  ["a short flattened trace", "TypeError: nil at f (/home/alice/a.js:1:1)", "TypeError: nil"],
  [
    "file URLs and paths after a colon",
    "Error: from file:///C:/Users/Jane%20Doe/secret/app.mjs ENOENT:/home/alice/secret/app.js",
    "Error: from app.mjs ENOENT:app.js",
  ],
  [
    "web addresses with keys in them",
    `Error: https://x.test/access#k=Ab1%5F${"c".repeat(40)} https://alice:secret@y.test/api?key=1 https://z.test/p?t=${"c".repeat(16)}&org=secret`,
    "Error: https://x.test/access y.test/api https://z.test/p",
  ],
  [
    "a quoted password",
    'Error: refused password="my secret words" for db::ef',
    "Error: refused for db::ef",
  ],
  [
    "an indented Python trace",
    '  Traceback (most recent call last):\n    File "/home/alice/a.py", line 1, in f\n      g()\n  ValueError: bad /home/alice/f.txt',
    "ValueError: bad f.txt",
  ],
  [
    "credentials by name",
    `Error: DB_PASSWORD=hunter22 password="O'Brian example value" {"token":"a \\"b\\" c"} secret='cut off here`,
    "Error: DB { }",
  ],
  [
    "folders with spaces",
    String.raw`Error: C:\Users\Jane Doe: denied, /Users/jane/Library/Application Support/Acme Corp/plan.db`,
    "Error: denied, plan.db",
  ],
  [
    "addresses, but not versions like them",
    "Error: Version=8.0.0.0 needs >=1.2.3.4 at [dead::beef]:443 and https://alice@corp.test/x host=10.0.0.1",
    "Error: Version=8.0.0.0 needs >=1.2.3.4 at and https://corp.test/x host=",
  ],
  [
    "a Python trace without indentation",
    'Traceback (most recent call last):\nFile "/home/alice/app.py", line 7, in <module>\nrun()\nRuntimeError: bad /home/alice/private.txt',
    "RuntimeError: bad private.txt",
  ],
  [
    "a folder with a long name",
    "Error: ENOENT /home/alice/Project Files/Private Client Documents/report.pdf @scope/pkg missing",
    "Error: ENOENT report.pdf @scope/pkg missing",
  ],
  [
    "a bare Windows home folder",
    String.raw`Error: C:\Users\jane permission denied`,
    "Error: permission denied",
  ],
  [
    "names that only look like credentials",
    "Error: set (tokenizer.pad_token = tokenizer.eos_token) with version (>= 2.1.0.5) from ssh://git@github.com/foo/bar.git in /srv/a.py",
    "Error: set (tokenizer.pad_token = tokenizer.eos_token) with version (>= 2.1.0.5) from ssh://git@github.com/foo/bar.git in a.py",
  ],
  [
    "git's hints",
    "error: failed to push some refs\nhint: Updates were rejected",
    "error: failed to push some refs",
  ],
  ["apt", "E: Unable to open /home/alice/x.deb", "E: Unable to open x.deb"],
  ["Windows line ends", "Error: boom\r\n    at load (/srv/a.js:1:1)\r\n", "Error: boom"],
  [
    "TypeScript",
    `src/lib/a.ts(12,7): error TS2322: Type 'string' is not assignable to type 'number'.
src/lib/b.ts(1,1): error TS2307: Cannot find module './c'.`,
    "error TS2322: Type 'string' is not assignable to type 'number'.",
  ],
  [
    "Java",
    `Exception in thread "main" java.lang.RuntimeException: start failed
\tat com.example.App.main(App.java:14)
Caused by: java.net.ConnectException: Connection refused: db.example.com/192.168.4.20:5432
\tat java.base/sun.nio.ch.Net.pollConnect(Native Method)
\t... 12 more`,
    "java.net.ConnectException: Connection refused: db.example.com",
  ],
  [
    "a Go panic",
    `panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x47b3a5]

goroutine 1 [running]:
main.main()
\t/home/alice/go/src/x/main.go:9 +0x1d
exit status 2`,
    "panic: runtime error: invalid memory address or nil pointer dereference",
  ],
  [
    "Go's compiler",
    `# example.com/x
./main.go:12:3: undefined: strngs.Builder`,
    "undefined: strngs.Builder",
  ],
  [
    "a Go log line",
    "2024/01/02 15:04:05 dial tcp 10.0.0.7:6379: connect: connection refused",
    "dial tcp: connect: connection refused",
  ],
  [
    "a Rust panic",
    `thread 'main' panicked at src/main.rs:4:37:
called \`Result::unwrap()\` on an \`Err\` value: Os { code: 2, kind: NotFound, message: "No such file or directory" }
note: run with \`RUST_BACKTRACE=1\` environment variable to display a backtrace`,
    'panicked: called `Result::unwrap()` on an `Err` value: Os { code: 2, kind: NotFound, message: "No such file or directory" }',
  ],
  [
    "rustc",
    `   Compiling shop v0.1.0 (/home/alice/shop)
error[E0382]: borrow of moved value: \`name\`
 --> src/main.rs:5:20
  |
5 |     println!("{name}");`,
    "error[E0382]: borrow of moved value: `name`",
  ],
  [
    "npm",
    `npm error code ERESOLVE
npm error ERESOLVE unable to resolve dependency tree
npm error While resolving: shop@1.0.0
npm error A complete log of this run can be found in: /home/alice/.npm/_logs/x.log`,
    "npm ERESOLVE unable to resolve dependency tree",
  ],
  [
    "a shell session",
    `alice@laptop:~/shop$ git push
fatal: could not read from '/home/alice/shop/.git/config': Permission denied`,
    "fatal: could not read from: Permission denied",
  ],
  [
    "a shell error with a system program",
    "bash: /usr/local/bin/terraform: No such file or directory",
    "bash: terraform: No such file or directory",
  ],
  ["ssh", "alice@203.0.113.9: Permission denied (publickey).", "Permission denied (publickey)."],
  [
    "IDs, hashes, addresses and times, but not codes or versions",
    `Error: job 3f2b8c1e-1c2d-4e5f-8a9b-0c1d2e3f4a5b at 2024-05-01T10:20:30.123Z failed with 0x80070005 in react@18.2.0 build 9f86d081884c7d659a2feaa0c55ad015 near 0x7ffd1234abcd for bob@example.com from fe80::1ff:fe23:4567:890a`,
    "Error: job at failed with 0x80070005 in react@18.2.0 build near for from",
  ],
  [
    "Windows paths",
    String.raw`System.IO.FileNotFoundException: Could not load C:\Users\Jane Doe\src\App\app.config for jane
   at App.Program.Main(String[] args) in C:\Users\Jane Doe\src\App\Program.cs:line 5`,
    "System.IO.FileNotFoundException: Could not load app.config for jane",
  ],
  ["a token", `Error: 401 for token ${token}\n    at x (/srv/a.js:1:1)`, "Error: 401 for token"],
  [
    "a name learned from a path",
    `Error: user alice has no quota\n    at x (/home/alice/a.js:1:1)`,
    "Error: user has no quota",
  ],
  [
    "words that would become bangs",
    `Error: assertion failed !ready\n    at x (/srv/a.js:1:1)`,
    "Error: assertion failed ready",
  ],
];

test.each(errors)("suggests a clean search for %s", (_, pasted, query) => {
  const got = cleanPaste(pasted);
  expect(got?.query).toBe(query);
  expect(got?.removed.length).toBeGreaterThan(0);
  expect(looksSensitiveQuery(got!.query)).toBe(false);
});

test.each([
  ["a sentence", "Why do I get permission denied in /var/log: is it my user?"],
  ["prose", "The deploy failed.\nWe saw an error on 10.0.0.3 around noon.\nAlice will look at it."],
  ["a heading", "Error handling in Go: a guide to /errors and wrapping"],
  ["an error with nothing to remove", "TypeError: x is not a function"],
  ["a URL", "https://example.com/docs/errors/TypeError?id=1234567890123"],
  [
    "commands",
    "cd /home/alice/shop\ndocker run -v /home/alice:/data alpine\ngrep -rn 'Error: x' /srv",
  ],
  [
    "JavaScript",
    `try {\n  await load("/home/alice/x");\n} catch (e) {\n  throw new TypeError("bad: " + e);\n}`,
  ],
  [
    "Python",
    `def f():\n    """\n    Raises:\n        ValueError: if x is bad\n    """\n    open("/tmp/x")`,
  ],
  ["settings", "error: true\npath: /home/alice/x\nfatal: false"],
  ["JSON", `{\n  "error": "none",\n  "path": "/home/alice"\n}`],
  ["a quoted search", 'grep "curl: (7) Connection refused" /var/log/syslog'],
  ["types", "interface State {\n  isError: boolean\n  error: string | null\n}"],
  ["an event handler", "function handle(\n  e: MouseEvent | KeyboardEvent\n) {}"],
  ["YAML", 'onError: retry\nerror: "something went wrong"\nretries: 3'],
  ["settings with words", "error: some text here\npath: /home/alice\nport: 80"],
  ["a Windows path", String.raw`E:\Users\Jane Doe\Documents\report.pdf`],
  ["a contact card", "E: Jane Doe (jane@example.com)\nT: +32 2 555 0100"],
  ["an address", "Rue de la Loi 16\n1000 Brussels"],
  ["nothing", " \n "],
])("leaves %s alone", (_, pasted) => {
  expect(cleanPaste(pasted)).toBeNull();
});

test("keeps the words around the paste, cleaned too", () => {
  const got = cleanPaste(
    "Error: no route\n    at x (/srv/a.js:1:1)",
    "nginx ",
    " in /home/alice/www",
  );
  expect(got?.query).toBe("nginx Error: no route in");
  expect(cleanPaste("Error: a b\n    at x (/srv/a.js:1:1)", "!so ")?.query).toBe("!so Error: a b");
});

test("stays fast on huge and hostile pastes", () => {
  const trace = `Error: boom\n${"    at f (/home/alice/a.js:1:1)\n".repeat(200_000)}`;
  const hostile = [
    "a",
    "a.",
    " ",
    "/",
    "a@",
    "1:",
    "0",
    "'/",
    "eyJaaaaaaaaaa-",
    "://a:",
    " at ",
    "\0",
    "C:\\Users\\a ",
  ];
  const started = performance.now();
  expect(cleanPaste(trace)?.query).toBe("Error: boom");
  for (const part of hostile) {
    const run = part.repeat(100_000);
    cleanPaste(run);
    cleanPaste(`Error: ${run}\n    at f (/x/a.js:1:1)`);
    looksSensitiveQuery(run);
  }
  expect(performance.now() - started).toBeLessThan(2_000);
});
