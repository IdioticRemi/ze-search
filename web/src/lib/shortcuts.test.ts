import { expect, test } from "vite-plus/test";
import { iconHost } from "./shortcuts";

test.each([
  ["https://www.example.com/a?b", "www.example.com"],
  ["https://EXAMPLE.com.:8443/", "example.com"],
  ["http://nas/", null],
  ["http://localhost:8096", null],
  ["http://192.168.1.5:8096", null],
  ["http://0x7f.1/", null],
  ["http://[fd00::1]/", null],
  ["http://jellyfin.home.arpa", null],
  ["http://nas.local./", null],
  ["ftp://example.com", null],
  ["https://me:pw@example.com/", null],
  ["https://@example.com/", null],
  ["https://example.com/@me", "example.com"],
  ["not a url", null],
])("icon host for %s is %s", (url, host) => {
  expect(iconHost(url)).toBe(host);
});
