/**
 * Static host for the PodGents official website (podgents.com).
 *
 * - `www.podgents.com` 301-redirects to the apex domain, preserving path and query.
 * - Everything else is served from the built `web/dist` bundle. Unknown paths fall back to
 *   `index.html` because the app uses the History API for plain paths like `/docs/self-hosting`.
 */
export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.hostname === "www.podgents.com") {
      url.hostname = "podgents.com";
      url.protocol = "https:";
      return Response.redirect(url.toString(), 301);
    }

    // Hosting metadata (`_headers`, `_redirects`) is consumed at deploy time, not served.
    if (url.pathname === "/_headers" || url.pathname === "/_redirects") {
      return new Response("Not Found", { status: 404 });
    }

    // Static website hosting has no control-plane API; return JSON 404 instead of SPA HTML fallback.
    if (url.pathname === "/api" || url.pathname.startsWith("/api/")) {
      return Response.json(
        {
          error: {
            code: "unavailable",
            message_key: "error.unavailable",
            retryable: false,
            schema_version: "v1",
            details: { reason: "no_server_instance" },
          },
        },
        { status: 404, headers: { "cache-control": "no-store" } },
      );
    }

    const response = await env.ASSETS.fetch(request);

    // Never let a stale HTML shell be cached by browsers or intermediary caches.
    const contentType = response.headers.get("content-type") ?? "";
    if (contentType.includes("text/html")) {
      const headers = new Headers(response.headers);
      headers.set("cache-control", "public, max-age=0, must-revalidate");
      return new Response(response.body, { status: response.status, headers });
    }

    return response;
  },
};
