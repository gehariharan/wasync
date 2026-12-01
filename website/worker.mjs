// Worker for gehariharan.com/watsagent. The pages and baked release data are
// static files in ./public. /wasync and /downloads/wasync redirect here.
const repository = "gehariharan/wasync";
const github = `https://github.com/${repository}`;
const base = "/watsagent";
const legacyBase = "/wasync";

export default {
  async fetch(request, env) {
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
    const download = key !== null;
    const releases = url.pathname === `${base}/releases.json`;
    if (!releases && !download) return env.ASSETS.fetch(request);
    if (download && !downloadKeys.has(key)) return env.ASSETS.fetch(request);
    if (!["GET", "HEAD"].includes(request.method)) {
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, HEAD" } });
    }

    let info;
    try {
      const dataURL = new URL(`${base}/releases.json`, url);
      const response = await env.ASSETS.fetch(new Request(dataURL, { method: "GET" }));
      if (!response.ok) throw new Error("Baked release data is unavailable");
      info = await response.json();
    } catch {
      return Response.json({ error: "Release information is temporarily unavailable", html_url: `${github}/releases` }, {
        status: 503,
        headers: { "Cache-Control": "no-store" },
      });
    }

    if (!info || typeof info.version !== "string" || !info.downloads) {
      if (download) {
        return new Response(null, { status: 302, headers: { Location: `${github}/releases`, "Cache-Control": "public, max-age=60" } });
      }
      return Response.json({ error: "No release has the Watsagent app yet", html_url: `${github}/releases` }, {
        status: 404,
        headers: { "Cache-Control": "public, max-age=60" },
      });
    }

    if (download) {
      const target = info.downloads[key]?.url || `${github}/releases`;
      return new Response(null, { status: 302, headers: { Location: target, "Cache-Control": "public, max-age=60" } });
    }
    return new Response(request.method === "HEAD" ? null : JSON.stringify(info), {
      headers: { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "public, max-age=300" },
    });
  },
};

const downloadKeys = new Set([
  "mac-arm64", "mac-amd64", "windows-amd64", "linux-amd64", "linux-arm64",
  "windows-amd64-zip", "mac-arm64-pkg", "mac-amd64-pkg",
]);
