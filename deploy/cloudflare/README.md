# Cloudflare deployment — podgents.com

Static hosting for the official website and documentation (`web/`), served at the zone apex.
`mail.podgents.com` (Cloud Mail worker) and the MX / SPF / DKIM records stay untouched.

- Worker: `podgents-site` (`worker.js`)
- Assets: `web/dist` (built by `npm run build` in `web/`)
- Routes: `podgents.com` (apex) + `www.podgents.com` → 301 to apex over https
- Unknown paths fall back to `index.html` so plain URLs like `/docs/self-hosting` work

## Redeploy

```bash
make site-deploy   # web-build + wrangler deploy from the repository root
```

Equivalently, by hand:

```bash
cd web && npm ci && npm run build && cd ..
cd deploy/cloudflare && npx wrangler@latest deploy
```

Credentials come from `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID`.

## Notes

- `run_worker_first: true` is required, otherwise static assets are served before the worker runs
  and the `www` → apex redirect never fires.
- The bundle talks to a control plane at the same origin (`/api`). On static hosting those calls
  return `404` JSON (`unavailable`), so `登录` / `开始使用` render the contact-us page instead of
  an error state. Point `VITE_PODGENTS_API_BASE` at a running instance and rebuild to wire the app up.
