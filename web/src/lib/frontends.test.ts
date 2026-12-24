import { expect, test } from "vite-plus/test";
import { destination } from "./frontends";

const INV = "https://inv.example";
const rules = [
  { site: "youtube.com", origin: INV },
  { site: "reddit.com", origin: "https://old.reddit.com" },
  { site: "x.com", origin: "http://nas:8080" },
  { site: "wiki.example", origin: "http://[fd00::1]:3000" },
];
const open = (url: string) => destination(url, rules)?.href ?? null;
const id = "dQw4w9WgXcQ";

test.each([
  // YouTube
  [`https://www.youtube.com/watch?v=${id}&t=42s#c`, `${INV}/watch?v=${id}&t=42s#c`],
  [`https://WWW.YouTube.com:443/watch?v=${id}`, `${INV}/watch?v=${id}`],
  [`http://m.youtube.com./shorts/${id}`, `${INV}/shorts/${id}`],
  [`https://youtu.be/${id}`, `${INV}/watch?v=${id}`],
  [`https://youtu.be/${id}?t=42&list=a%20b#x`, `${INV}/watch?v=${id}&t=42&list=a%20b#x`],
  [`https://www.youtube-nocookie.com/embed/${id}`, `${INV}/embed/${id}`],
  [`https://music.youtube.com/watch?v=${id}`, `${INV}/watch?v=${id}`],
  ["https://www.youtube.com/@handle/videos", `${INV}/@handle/videos`],
  ["https://www.youtube.com/results?search_query=a+b", `${INV}/results?search_query=a+b`],
  ["https://www.youtube.com/@handle/", `${INV}/@handle`],
  // Reddit
  ["https://www.reddit.com/u/spez/submitted", "https://old.reddit.com/user/spez/submitted"],
  [
    "https://www.reddit.com/r/golang/comments/abc/t/?x=1#y",
    "https://old.reddit.com/r/golang/comments/abc/t/?x=1#y",
  ],
  ["https://de.reddit.com/r/golang", "https://old.reddit.com/r/golang"],
  ["https://redd.it/abc12", "https://old.reddit.com/comments/abc12"],
  ["https://www.reddit.com/gallery/abc12", "https://old.reddit.com/comments/abc12"],
  // X / Twitter
  ["https://twitter.com/user/status/123?s=20", "http://nas:8080/user/status/123?s=20"],
  ["https://x.com/i/web/status/123", "http://nas:8080/i/status/123"],
  ["https://mobile.twitter.com/user", "http://nas:8080/user"],
  ["https://x.com/hashtag/golang/", "http://nas:8080/hashtag/golang"],
  // Any other site
  ["https://en.wiki.example/a%2Fb//c?q=1&q=2#frag", "http://[fd00::1]:3000/a%2Fb//c?q=1&q=2#frag"],
])("%s opens in the front end", (url, want) => expect(open(url)).toBe(want));

test.each([
  // Other sites that only look alike
  `https://notyoutube.com/watch?v=${id}`,
  `https://youtube.com.evil.example/watch?v=${id}`,
  `https://evil.example/youtube.com/watch?v=${id}`,
  `https://youtube.com@evil.example/watch?v=${id}`,
  `https://notyoutu.be/${id}`,
  "https://netflix.com/user",
  "https://notwiki.example/",
  // Other services on the site's hosts
  `https://www.youtube.com:8443/watch?v=${id}`,
  `https://user:pw@www.youtube.com/watch?v=${id}`,
  "https://studio.youtube.com/",
  "https://i.redd.it/abc.jpg",
  "https://ads.reddit.com/",
  "https://help.twitter.com/en",
  // Pages the front end doesn't have
  "https://www.youtube.com/watch",
  "https://www.youtube.com/feed/history",
  `https://youtu.be/${id}/more`,
  "https://youtu.be/short",
  "https://music.youtube.com/explore",
  "https://www.reddit.com/settings",
  "https://www.reddit.com/r/golang/s/AbCdEf1234",
  "https://www.reddit.com/r/golang/comments",
  "https://www.reddit.com/user/spez/m/sets/",
  "https://x.com/settings",
  "https://x.com/i/spaces/1",
  // Already there, or not a web page
  "https://old.reddit.com/r/golang",
  "javascript:alert(1)",
  "not a url",
])("%s opens as it is", (url) => expect(open(url)).toBeNull());

test("the most specific rule wins, and the label keeps the port", () => {
  const list = [
    { site: "wiki.example", origin: "https://a.example" },
    { site: "en.wiki.example", origin: "https://b.example:81" },
  ];
  expect(destination("https://en.wiki.example/x", list)).toEqual({
    href: "https://b.example:81/x",
    host: "b.example:81",
  });
  expect(destination("https://fr.wiki.example/x", list)?.host).toBe("a.example");
  expect(destination("https://en.wiki.example/x", [])).toBeNull();
  const samePort = [{ site: "wiki.example", origin: "https://wiki.example:8443" }];
  expect(destination("https://wiki.example/x", samePort)?.href).toBe("https://wiki.example:8443/x");
});
