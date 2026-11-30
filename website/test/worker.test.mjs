// Runs the Worker with a fake GitHub API, cache and static-file binding.
import assert from "node:assert/strict";
import { afterEach, beforeEach, test } from "node:test";
import worker from "../worker.mjs";

const github = "https://github.com/gehariharan/wasync";
const realDateNow = Date.now;
const MINUTE = 60 * 1000;
const HOUR = 60 * MINUTE;

let now;
let cache;
let githubCalls;
let githubAnswer;

function makeCache(store = new Map()) {
  return {
    store,
    match: async request => {
      const item = store.get(request.url);
      if (!item) return undefined;
      if (now >= item.expiresAt) {
        store.delete(request.url);
        return undefined;
      }
      return item.response.clone();
    },
    put: async (request, response) => {
      const cc = response.headers.get("Cache-Control") || "";
      const match = /max-age=(\d+)/.exec(cc);
      const maxAgeMs = match ? Number(match[1]) * 1000 : 0;
      store.set(request.url, { response: response.clone(), expiresAt: now + maxAgeMs });
    },
  };
}

beforeEach(() => {
  now = Date.UTC(2026, 11, 1, 0, 0, 0);
  Date.now = () => now;
  const fakeCache = makeCache();
  cache = fakeCache.store;
  globalThis.caches = { default: fakeCache };
  githubCalls = [];
  githubAnswer = () => Response.json([]);
  globalThis.fetch = async (url, init) => {
    githubCalls.push({ url: String(url), init });
    return githubAnswer();
  };
});

afterEach(() => {
  Date.now = realDateNow;
});

function release(version, { published, draft = false, files }) {
  return {
    tag_name: `v${version}`,
    draft,
    prerelease: version.includes("-"),
    published_at: published,
    assets: files.map((suffix, i) => ({ name: `wasync_${version}_${suffix}`, size: 1000 * (i + 1) })),
  };
}

const appFiles = ["darwin_arm64.dmg", "darwin_amd64.dmg", "windows_amd64-setup.exe", "linux_amd64.tar.gz", "linux_arm64.tar.gz"];
// What today's releases look like: no .dmg yet.
const cliFiles = ["darwin_arm64.pkg", "darwin_amd64.pkg", "windows_amd64-setup.exe", "windows_amd64.zip", "linux_amd64.tar.gz", "linux_arm64.tar.gz"];

async function get(path, { method = "GET", env = {} } = {}) {
  const waits = [];
  const assets = { fetch: async request => new Response(`static ${new URL(request.url).pathname}`, { status: 200 }) };
  const response = await worker.fetch(new Request(`https://gehariharan.com${path}`, { method }), { ASSETS: assets, ...env }, {
    waitUntil: promise => waits.push(promise),
  });
  await Promise.all(waits);
  return response;
}

test("the old address and the bare download folder lead to the install options", async () => {
  for (const path of ["/downloads/wasync", "/downloads/wasync/", "/downloads/wasync/mac", "/watsagent/download", "/watsagent/download/"]) {
    const response = await get(path);
    assert.equal(response.status, 301, path);
    assert.equal(response.headers.get("Location"), "https://gehariharan.com/watsagent/installoptions/", path);
  }
});

test("the old /wasync pages move to /watsagent and keep the query", async () => {
  for (const [path, target] of [
    ["/wasync", "https://gehariharan.com/watsagent/"],
    ["/wasync/", "https://gehariharan.com/watsagent/"],
    ["/wasync?ref=x", "https://gehariharan.com/watsagent/?ref=x"],
    ["/wasync/?ref=x", "https://gehariharan.com/watsagent/?ref=x"],
    ["/wasync/download", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/download/", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/installoptions/", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/installoptions/?ref=old#linux", "https://gehariharan.com/watsagent/installoptions/?ref=old"],
    ["/wasync/download/mac-arm64?x=1", "https://gehariharan.com/watsagent/download/mac-arm64?x=1"],
  ]) {
    const response = await get(path);
    assert.equal(response.status, 301, path);
    assert.equal(response.headers.get("Location"), target, path);
  }
  assert.equal(githubCalls.length, 0);
});

test("pages and unknown download names are static files", async () => {
  for (const path of ["/watsagent/", "/watsagent/installoptions/", "/watsagent/app.js", "/watsagent/download/nope", "/watsagent/download/constructor"]) {
    const response = await get(path);
    assert.equal(await response.text(), `static ${path}`, path);
  }
  assert.equal(githubCalls.length, 0);
});

test("before any release has the app, the page hears 404 and downloads open the releases list", async () => {
  githubAnswer = () => Response.json([release("0.1.0-preview.20261126105548", { published: "2026-11-26T11:05:15Z", files: cliFiles })]);
  const info = await get("/watsagent/releases.json");
  assert.equal(info.status, 404);
  assert.match((await info.json()).error, /No release has the Watsagent app yet/);
  const download = await get("/watsagent/download/windows-amd64");
  assert.equal(download.status, 302);
  assert.equal(download.headers.get("Location"), `${github}/releases`);
  assert.equal(githubCalls.length, 1, "the empty answer is cached too");
});

test("the newest published release with every app installer is offered", async () => {
  githubAnswer = () => Response.json([
    release("0.2.0", { published: "2026-12-01T00:00:00Z", files: appFiles }),
    release("0.3.0", { published: "2026-12-03T00:00:00Z", draft: true, files: appFiles }),
    release("0.2.1", { published: "2026-12-02T00:00:00Z", files: appFiles.slice(1) }),
    release("0.1.9", { published: "2026-11-30T00:00:00Z", files: [...appFiles, "windows_amd64.zip"] }),
  ]);
  const response = await get("/watsagent/releases.json");
  assert.equal(response.status, 200);
  const info = await response.json();
  assert.equal(info.version, "0.2.0");
  assert.equal(info.checksums_url, `${github}/releases/download/v0.2.0/checksums.txt`);
  assert.deepEqual(Object.keys(info.downloads).sort(), ["linux-amd64", "linux-arm64", "mac-amd64", "mac-arm64", "windows-amd64"]);
  assert.deepEqual(info.downloads["mac-arm64"], {
    file: "wasync_0.2.0_darwin_arm64.dmg",
    size: 1000,
    url: `${github}/releases/download/v0.2.0/wasync_0.2.0_darwin_arm64.dmg`,
  });
  const download = await get("/watsagent/download/linux-arm64");
  assert.equal(download.status, 302);
  assert.equal(download.headers.get("Location"), `${github}/releases/download/v0.2.0/wasync_0.2.0_linux_arm64.tar.gz`);
  assert.equal(githubCalls.length, 1, "release information is cached");
});

test("optional files are listed when the release has them", async () => {
  githubAnswer = () => Response.json([release("0.2.0", { published: "2026-12-01T00:00:00Z", files: [...appFiles, "windows_amd64.zip", "darwin_arm64.pkg"] })]);
  const info = await (await get("/watsagent/releases.json")).json();
  assert.equal(info.downloads["windows-amd64-zip"].file, "wasync_0.2.0_windows_amd64.zip");
  assert.equal(info.downloads["mac-arm64-pkg"].file, "wasync_0.2.0_darwin_arm64.pkg");
  assert.equal(info.downloads["mac-amd64-pkg"], undefined);
});

test("when GitHub fails with nothing cached, the page hears 503 and downloads still reach GitHub", async () => {
  githubAnswer = () => new Response("rate limited", { status: 403 });
  const info = await get("/watsagent/releases.json");
  assert.equal(info.status, 503);
  assert.equal(info.headers.get("Cache-Control"), "no-store");
  const download = await get("/watsagent/download/mac-arm64");
  assert.equal(download.status, 302);
  assert.equal(download.headers.get("Location"), `${github}/releases`);
  assert.equal(download.headers.get("Cache-Control"), "no-store");
});

test("final versions are accepted and ordered above every 0.1.0-preview build", async () => {
  for (const finalVersion of ["0.1.0", "1.0.0"]) {
    const fakeCache = makeCache();
    cache = fakeCache.store;
    globalThis.caches = { default: fakeCache };
    githubCalls = [];
    // Even if a preview was published later and appears first in GitHub's list,
    // the final release wins.
    githubAnswer = () => Response.json([
      release("0.1.0-preview.20261129192033", { published: "2026-12-05T00:00:00Z", files: appFiles }),
      release(finalVersion, { published: "2026-12-01T00:00:00Z", files: appFiles }),
    ]);
    const response = await get("/watsagent/releases.json");
    assert.equal(response.status, 200);
    assert.match(githubCalls[0].url, /per_page=100$/);
    const info = await response.json();
    assert.equal(info.version, finalVersion);
    const download = await get("/watsagent/download/mac-arm64");
    assert.equal(download.status, 302);
    assert.equal(download.headers.get("Location"), `${github}/releases/download/v${finalVersion}/wasync_${finalVersion}_darwin_arm64.dmg`);
  }
});

test("a newer pre-release is not offered once a final release exists", async () => {
  githubAnswer = () => Response.json([
    release("1.1.0-rc.1", { published: "2026-12-05T00:00:00Z", files: appFiles }),
    release("1.0.0", { published: "2026-12-01T00:00:00Z", files: appFiles }),
    release("0.1.0-preview.20261129192033", { published: "2026-11-29T00:00:00Z", files: appFiles }),
  ]);
  const response = await get("/watsagent/releases.json");
  assert.equal(response.status, 200);
  assert.equal((await response.json()).version, "1.0.0");
  const download = await get("/watsagent/download/windows-amd64");
  assert.equal(download.headers.get("Location"), `${github}/releases/download/v1.0.0/wasync_1.0.0_windows_amd64-setup.exe`);
});

test("while there is no final release, the highest pre-release is offered", async () => {
  githubAnswer = () => Response.json([
    release("0.1.0-preview.20261129192033", { published: "2026-11-29T00:00:00Z", files: appFiles }),
    release("1.1.0-rc.1", { published: "2026-11-20T00:00:00Z", files: appFiles }),
  ]);
  const response = await get("/watsagent/releases.json");
  assert.equal(response.status, 200);
  assert.equal((await response.json()).version, "1.1.0-rc.1");
});

test("a final release older than more than 20 previews still wins", async () => {
  const previews = Array.from({ length: 25 }, (_, i) => {
    const day = String(25 - i).padStart(2, "0");
    return release(`0.1.0-preview.202612${day}000000`, { published: `2026-12-${day}T00:00:00Z`, files: appFiles });
  });
  githubAnswer = () => Response.json([
    ...previews,
    release("1.0.0", { published: "2026-11-30T00:00:00Z", files: appFiles }),
  ]);
  const response = await get("/watsagent/releases.json");
  assert.equal(response.status, 200);
  assert.equal((await response.json()).version, "1.0.0");
});

test("a successful release lookup is cached for an hour and refreshes in the background after that", async () => {
  githubAnswer = () => Response.json([release("1.0.0", { published: "2026-12-01T00:00:00Z", files: appFiles })]);
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");
  assert.equal(githubCalls.length, 1);

  // Within the hour, neither releases.json nor download redirects hit GitHub again.
  now += 59 * MINUTE;
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");
  const dl = await get("/watsagent/download/windows-amd64");
  assert.equal(dl.headers.get("Location"), `${github}/releases/download/v1.0.0/wasync_1.0.0_windows_amd64-setup.exe`);
  assert.equal(githubCalls.length, 1);

  // Once an hour has passed, a request serves the cached release immediately
  // and refreshes the cache in the background for the next visitor.
  githubAnswer = () => Response.json([release("1.1.0", { published: "2026-12-01T01:00:00Z", files: appFiles })]);
  now += 2 * MINUTE;
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");
  assert.equal(githubCalls.length, 2);

  // The next request gets the refreshed release and stays cached for another hour.
  now += 30 * MINUTE;
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.1.0");
  assert.equal(githubCalls.length, 2);
});

test("when a fresh lookup fails, the Worker keeps serving the last good release", async () => {
  githubAnswer = () => Response.json([release("1.0.0", { published: "2026-12-01T00:00:00Z", files: appFiles })]);
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");
  assert.equal(githubCalls.length, 1);

  // Two hours later, GitHub is rate-limiting: still serve 1.0.0, not 503 or /releases.
  now += 2 * HOUR;
  githubAnswer = () => new Response("rate limited", { status: 403 });
  const info = await get("/watsagent/releases.json");
  assert.equal(info.status, 200);
  assert.equal((await info.json()).version, "1.0.0");
  assert.equal(githubCalls.length, 2);

  // A download right after does not hammer GitHub during the retry cooldown
  // and still points directly at the cached release asset.
  now += 30 * 1000;
  const dl = await get("/watsagent/download/mac-arm64");
  assert.equal(dl.status, 302);
  assert.equal(dl.headers.get("Location"), `${github}/releases/download/v1.0.0/wasync_1.0.0_darwin_arm64.dmg`);
  assert.equal(githubCalls.length, 2);

  // Even a day later with a network error (and after a fresh isolate restart
  // sharing only the edge cache), the last good copy still survives.
  now += 24 * HOUR;
  globalThis.caches = { default: makeCache(cache) };
  githubAnswer = () => { throw new Error("network down"); };
  const afterRestart = await get("/watsagent/releases.json");
  assert.equal(afterRestart.status, 200);
  assert.equal((await afterRestart.json()).version, "1.0.0");
  assert.equal(githubCalls.length, 3);

  // Once GitHub recovers after the cooldown, the next visit refreshes the cache.
  now += 5 * MINUTE;
  githubAnswer = () => Response.json([release("1.2.0", { published: "2026-12-02T03:00:00Z", files: appFiles })]);
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");
  assert.equal(githubCalls.length, 4);
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.2.0");
  assert.equal(githubCalls.length, 4);
});

test("if the edge cache evicts the entry, the isolate still keeps serving its last good copy when GitHub fails", async () => {
  githubAnswer = () => Response.json([release("1.0.0", { published: "2026-12-01T00:00:00Z", files: appFiles })]);
  assert.equal((await (await get("/watsagent/releases.json")).json()).version, "1.0.0");

  cache.clear();
  now += 2 * HOUR;
  githubAnswer = () => new Response("server error", { status: 500 });
  const dl = await get("/watsagent/download/linux-amd64");
  assert.equal(dl.status, 302);
  assert.equal(dl.headers.get("Location"), `${github}/releases/download/v1.0.0/wasync_1.0.0_linux_amd64.tar.gz`);
});

test("after a cached empty answer expires, a GitHub failure still falls back because no good copy was cached", async () => {
  githubAnswer = () => Response.json([release("0.1.0-preview.20261126105548", { published: "2026-11-26T11:05:15Z", files: cliFiles })]);
  assert.equal((await get("/watsagent/releases.json")).status, 404);
  assert.equal(githubCalls.length, 1);

  now += 3 * MINUTE;
  githubAnswer = () => new Response("rate limited", { status: 403 });
  assert.equal((await get("/watsagent/releases.json")).status, 503);
  const dl = await get("/watsagent/download/mac-arm64");
  assert.equal(dl.status, 302);
  assert.equal(dl.headers.get("Location"), `${github}/releases`);
  assert.equal(githubCalls.length, 3);
});

test("only GET and HEAD reach the release routes", async () => {
  const response = await get("/watsagent/releases.json", { method: "POST" });
  assert.equal(response.status, 405);
  assert.equal(githubCalls.length, 0);
});
