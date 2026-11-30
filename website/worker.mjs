// Worker for gehariharan.com/watsagent. The pages are static files in ./public.
// /wasync and /downloads/wasync redirect here. This code answers:
//   /watsagent/releases.json
//   /watsagent/download/<key>
//   /watsagent/download, /wasync/download, /downloads/wasync[/...]   a redirect to the install options
//   /wasync, /wasync/<path>   a redirect to the same page under /watsagent, keeping the query
const repository = "gehariharan/wasync";
const github = `https://github.com/${repository}`;
const base = "/watsagent";
const legacyBase = "/wasync";
const versionPattern = /^v([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9][A-Za-z0-9.-]*)?)$/;

// Cache timings. A successful release lookup stays fresh for an hour and is
// kept in Cloudflare's edge cache for a week so the site keeps serving the last
// good release if GitHub is rate-limiting or unreachable. A failed background
// refresh waits retryDelayMs before trying GitHub again.
const freshMs = 60 * 60 * 1000;
const staleMaxAge = 7 * 24 * 60 * 60;
const emptyMaxAge = 120;
const emptyMs = emptyMaxAge * 1000;
const retryDelayMs = 2 * 60 * 1000;

// Page key -> release file suffix. A release is offered only when it has every
// required file; the others are listed when present.
const assets = {
  "mac-arm64": { suffix: "darwin_arm64.dmg", required: true },
  "mac-amd64": { suffix: "darwin_amd64.dmg", required: true },
  "windows-amd64": { suffix: "windows_amd64-setup.exe", required: true },
  "linux-amd64": { suffix: "linux_amd64.tar.gz", required: true },
  "linux-arm64": { suffix: "linux_arm64.tar.gz", required: true },
  "windows-amd64-zip": { suffix: "windows_amd64.zip" },
  "mac-arm64-pkg": { suffix: "darwin_arm64.pkg" },
  "mac-amd64-pkg": { suffix: "darwin_amd64.pkg" },
};
const required = Object.values(assets).filter(asset => asset.required);

function parseVersion(tag) {
  const match = versionPattern.exec(tag || "");
  if (!match) return null;
  const version = match[1];
  const dash = version.indexOf("-");
  const coreText = dash === -1 ? version : version.slice(0, dash);
  const coreParts = coreText.split(".");
  if (coreParts.some(p => p.length > 1 && p.startsWith("0"))) return null;
  const core = coreParts.map(Number);
  let pre = [];
  if (dash !== -1) {
    pre = version.slice(dash + 1).split(".");
    if (pre.some(id => id === "")) return null;
  }
  return { version, core, pre };
}

function compareIdent(a, b) {
  const numA = /^[0-9]+$/.test(a);
  const numB = /^[0-9]+$/.test(b);
  if (numA && numB) {
    const ba = BigInt(a);
    const bb = BigInt(b);
    return ba > bb ? 1 : ba < bb ? -1 : 0;
  }
  if (numA) return -1;
  if (numB) return 1;
  return a > b ? 1 : a < b ? -1 : 0;
}

function compareVersions(a, b) {
  for (let i = 0; i < 3; i++) {
    if (a.core[i] !== b.core[i]) return a.core[i] > b.core[i] ? 1 : -1;
  }
  // A final release is newer than any pre-release of the same version.
  if (a.pre.length === 0 && b.pre.length === 0) return 0;
  if (a.pre.length === 0) return 1;
  if (b.pre.length === 0) return -1;
  const len = Math.min(a.pre.length, b.pre.length);
  for (let i = 0; i < len; i++) {
    const c = compareIdent(a.pre[i], b.pre[i]);
    if (c !== 0) return c;
  }
  return a.pre.length > b.pre.length ? 1 : a.pre.length < b.pre.length ? -1 : 0;
}

function describe(releases) {
  const candidates = [];
  for (const item of releases) {
    if (!item || item.draft) continue;
    const parsed = parseVersion(item.tag_name);
    if (!parsed) continue;
    const complete = required.every(a =>
      item.assets?.some(asset => asset.name === `wasync_${parsed.version}_${a.suffix}`)
    );
    if (complete) candidates.push({ item, parsed });
  }
  if (candidates.length === 0) return null;
  // Offer the highest final release; a pre-release only while there is no
  // final release. Final releases outrank pre-releases of the same or lower
  // number regardless of publication time or GitHub list order.
  const finals = candidates.filter(c => !c.item.prerelease && c.parsed.pre.length === 0);
  const pool = finals.length > 0 ? finals : candidates;
  pool.sort((a, b) =>
    compareVersions(b.parsed, a.parsed) ||
    (b.item.published_at || "").localeCompare(a.item.published_at || "")
  );
  const { item: release, parsed: { version } } = pool[0];
  const downloads = {};
  for (const [key, a] of Object.entries(assets)) {
    const file = `wasync_${version}_${a.suffix}`;
    const asset = release.assets.find(entry => entry.name === file);
    if (asset) downloads[key] = { file, size: asset.size, url: `${github}/releases/download/v${version}/${file}` };
  }
  return {
    version,
    published_at: release.published_at,
    html_url: `${github}/releases/tag/v${version}`,
    checksums_url: `${github}/releases/download/v${version}/checksums.txt`,
    downloads,
  };
}

// Per-cache-instance isolate state: deduplicates concurrent background
// refreshes and keeps an in-memory backup of the last good release in case the
// edge cache evicts it before a GitHub outage.
const isolateState = new WeakMap();
function stateFor(cache) {
  let state = isolateState.get(cache);
  if (!state) {
    state = { lastGood: null, refreshing: null };
    isolateState.set(cache, state);
  }
  return state;
}

async function fetchRelease() {
  const headers = { Accept: "application/vnd.github+json", "User-Agent": "wasync-site" };
  const response = await fetch(`https://api.github.com/repos/${repository}/releases?per_page=100`, {
    headers, signal: AbortSignal.timeout(10000),
  });
  if (!response.ok) throw new Error("Release service is temporarily unavailable");
  const data = await response.json();
  if (!Array.isArray(data)) throw new Error("Release service returned an unexpected response");
  return describe(data);
}

function putCache(cache, cacheKey, entry, maxAge) {
  return cache.put(cacheKey, Response.json(entry, {
    headers: { "Cache-Control": `public, max-age=${maxAge}` },
  }));
}

function scheduleRefresh(cache, cacheKey, previous, context, state) {
  if (state.refreshing) return;
  const run = (async () => {
    try {
      const release = await fetchRelease();
      if (release) {
        const fresh = { release, fetchedAt: Date.now() };
        state.lastGood = fresh;
        await putCache(cache, cacheKey, fresh, staleMaxAge);
        return;
      }
    } catch {
      // GitHub failed: keep serving the last good release info.
    }
    const kept = {
      release: previous.release,
      fetchedAt: previous.fetchedAt,
      retryAfter: Date.now() + retryDelayMs,
    };
    state.lastGood = kept;
    try {
      await putCache(cache, cacheKey, kept, staleMaxAge);
    } catch {
      // Keep the in-memory copy even if the edge cache write fails.
    }
  })().finally(() => {
    if (state.refreshing === run) state.refreshing = null;
  });
  state.refreshing = run;
  context.waitUntil(run);
}

// The release description, or null while no release has the app installers.
// Good lookups stay fresh for an hour, refresh in the background after that,
// and keep serving the last good copy if GitHub fails.
async function releaseInfo(request, context) {
  const cache = caches.default;
  const state = stateFor(cache);
  const cacheURL = new URL(`${base}/releases.json`, request.url);
  cacheURL.hostname = "gehariharan.com";
  const cacheKey = new Request(cacheURL);
  const now = Date.now();

  let entry = null;
  const cached = await cache.match(cacheKey);
  if (cached) {
    try {
      entry = await cached.json();
    } catch {
      entry = null;
    }
  }

  if (entry?.release) {
    const fetchedAt = typeof entry.fetchedAt === "number" ? entry.fetchedAt : 0;
    const normalized = { ...entry, fetchedAt };
    if (!state.lastGood || fetchedAt >= state.lastGood.fetchedAt) {
      state.lastGood = normalized;
    }
    if (now - fetchedAt >= freshMs && !(entry.retryAfter && now < entry.retryAfter)) {
      scheduleRefresh(cache, cacheKey, normalized, context, state);
    }
    return entry.release;
  }

  if (entry && entry.release === null && typeof entry.fetchedAt === "number" && now - entry.fetchedAt < emptyMs) {
    return null;
  }

  if (state.lastGood) {
    const good = state.lastGood;
    if (now - good.fetchedAt < freshMs) {
      context.waitUntil(putCache(cache, cacheKey, good, staleMaxAge));
    } else if (!(good.retryAfter && now < good.retryAfter)) {
      scheduleRefresh(cache, cacheKey, good, context, state);
    }
    return good.release;
  }

  const release = await fetchRelease();
  if (release) {
    const fresh = { release, fetchedAt: Date.now() };
    state.lastGood = fresh;
    context.waitUntil(putCache(cache, cacheKey, fresh, staleMaxAge));
  } else {
    context.waitUntil(putCache(cache, cacheKey, { release: null, fetchedAt: Date.now() }, emptyMaxAge));
  }
  return release;
}

export default {
  async fetch(request, env, context) {
    const url = new URL(request.url);
    if (url.pathname === "/downloads/wasync" || url.pathname.startsWith("/downloads/wasync/") ||
        url.pathname === `${base}/download` || url.pathname === `${base}/download/` ||
        url.pathname === `${legacyBase}/download` || url.pathname === `${legacyBase}/download/`) {
      return Response.redirect(new URL(`${base}/installoptions/`, url).toString(), 301);
    }
    if (url.pathname === legacyBase) {
      return Response.redirect(new URL(`${base}/${url.search}`, url).toString(), 301);
    }
    if (url.pathname.startsWith(`${legacyBase}/`)) {
      return Response.redirect(new URL(base + url.pathname.slice(legacyBase.length) + url.search, url).toString(), 301);
    }
    const key = url.pathname.startsWith(`${base}/download/`) ? url.pathname.slice(`${base}/download/`.length) : null;
    const download = key !== null && Object.hasOwn(assets, key);
    if (url.pathname !== `${base}/releases.json` && !download) return env.ASSETS.fetch(request);
    if (!["GET", "HEAD"].includes(request.method)) {
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, HEAD" } });
    }
    try {
      const info = await releaseInfo(request, context);
      if (download) {
        const target = info?.downloads[key]?.url || `${github}/releases`;
        return new Response(null, { status: 302, headers: { Location: target, "Cache-Control": "public, max-age=60" } });
      }
      if (!info) {
        return Response.json({ error: "No release has the Watsagent app yet", html_url: `${github}/releases` }, {
          status: 404, headers: { "Cache-Control": "public, max-age=60" },
        });
      }
      return new Response(request.method === "HEAD" ? null : JSON.stringify(info), {
        headers: { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "public, max-age=300" },
      });
    } catch {
      if (download) {
        return new Response(null, { status: 302, headers: { Location: `${github}/releases`, "Cache-Control": "no-store" } });
      }
      return Response.json({ error: "Release information is temporarily unavailable", html_url: `${github}/releases` }, {
        status: 503, headers: { "Cache-Control": "no-store" },
      });
    }
  },
};
