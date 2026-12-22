// English copy (/en/ path). Shape must mirror zh.ts.
import type zh from './zh';

const en: typeof zh = {
  locale: 'en',
  altPath: '/',
  altLabel: '中文',
  meta: {
    title: 'Soulink — Share your AI sparks with friends in one command',
    desc: 'Soulink is an open-source tunneling tool with browser OIDC login (recommended) and no-login guest sharing: one command turns a local port into a public HTTPS URL.',
  },
  nav: { brand: 'Soulink', quickstart: 'Quickstart', features: 'Features', tiers: 'Tiers', faq: 'FAQ', github: 'GitHub', theme: 'Toggle theme' },
  hero: {
    badge: 'OIDC login · Auto-refresh · Guest mode too',
    titleA: 'Share your AI sparks',
    titleB: 'with friends, in one command',
    sub: 'Authorize once in the browser to unlock fixed domains and higher quotas — or skip login and go live with a single command.',
  },
  features: {
    title: 'Features',
    items: [
      { t: 'OIDC login (recommended)', d: 'Browser authorization code + PKCE; access tokens refresh automatically, with no manual token handling.' },
      { t: 'Fixed domains & higher quotas', d: 'After login, claim a subdomain like myapp.tunnel.soulink.cam and unlock higher concurrency and traffic quotas.' },
      { t: 'Guest mode without login', d: 'Run soulink http 3000 with no account and get a random public URL for quick demos and debugging.' },
      { t: 'Single binary', d: 'Written in Go, zero dependencies. macOS / Linux / Windows, one-command install.' },
      { t: 'Credential safety', d: 'Credentials live in a 0600 file; refresh tokens rotate automatically and logout revokes tokens and removes local credentials.' },
      { t: 'Open-source client', d: 'MIT licensed, fully open on GitHub — transparent and auditable.' },
    ],
  },
  quickstart: {
    s1t: '1. Install',
    copy: 'Copy',
    copied: 'Copied ✓',
    s1note: 'The installer falls back to mirrors automatically; to pin one explicitly:',
    winZip: 'Or grab the zip from Releases and run it directly.',
    s2t: '2. Log in (recommended)',
    s2d: 'Complete OIDC authorization in your browser; the CLI records the service endpoint and refreshes tokens for you:',
    oidcNote: 'Default identity service: https://auth.soulink.cam; equivalent command: soulink login.',
    s3t: '3. Share a local service',
    s3d: 'Expose local port 3000 with a fixed subdomain after login:',
    consoleHint: 'Console UI (tunnels, live usage and quotas):',
    s4t: '4. No login? Use guest mode',
    s4d: 'No account or login needed — run it directly for a random domain:',
    guestNote: 'Guest tunnels are time-limited, share concurrency and bandwidth, have traffic quotas, and only allow loopback targets. Log in for fixed domains or higher quotas.',
  },
  tiers: {
    title: 'Tiers & quotas',
    desc: 'Guest tunnels work out of the box; logging in unlocks fixed domains and higher quotas.',
    cols: ['Tier', 'Subdomain', 'Concurrent tunnels', 'Bandwidth', 'Traffic quota'],
    rows: [
      ['guest (no login)', 'Random, reclaimed after 4h', 'Shared pool of 20', '256 KB/s shared', '200 MB/day per tunnel'],
      ['free', 'Custom domain', '3 (random ≤ 2)', '512 KB/s', '100 MB/day · 1 GB/month'],
      ['pro', '3 reserved domains', '10', '1 MB/s', '5 GB/day · 100 GB/month'],
      ['max', '10 reserved domains', '50', '5 MB/s', '100 GB/day · 1 TB/month'],
    ],
    note: 'These are current default quotas; the console shows the effective values.',
  },
  faq: {
    title: 'FAQ',
    items: [
      {
        q: 'What is OIDC login, and how does it differ from the old token flow?',
        a: 'Running <code>soulink auth login</code> opens the browser to sign in via the identity service (default <code>https://auth.soulink.cam</code>) using authorization code + PKCE, refreshes tokens automatically, and records the Tunnel endpoint. The legacy <code>soulink config set token</code> still works for CI or scripts.',
      },
      {
        q: 'Can I use it without logging in? What are the limits?',
        a: 'Yes — guest mode gives a random domain (<code>xxx.tunnel.soulink.cam</code>), reclaimed after 4 hours, with site-wide shared concurrency and bandwidth, 200 MB/day per tunnel, and loopback-only targets. Run <code>soulink auth login</code> for fixed domains and higher quotas.',
      },
      {
        q: 'Where is the console?',
        a: 'Console UI: <a href="https://tunnel.soulink.cam" target="_blank" rel="noopener">https://tunnel.soulink.cam</a>. After login you can view tunnels, live usage, and current quotas.',
      },
      {
        q: 'My login expired, I switched machines, or I want to log out?',
        a: 'Access tokens refresh automatically when near expiry. If the refresh token also expires or is revoked, run <code>soulink auth login</code> again. Running <code>soulink auth logout</code> revokes the refresh token and removes the local credential file.',
      },
      {
        q: 'Getting a 403 like "Host not allowed" or "Origin not allowed"?',
        a: 'That is your local service enforcing a Host/Origin allowlist: the tunnel forwards the visitor\'s Host and Origin (the public domain) unchanged. Note: pages built by Vite & co. load JS via <code>&lt;script type="module"&gt;</code>, and browsers always send an Origin header on those requests — the classic symptom is the HTML loads but every JS/CSS file 403s. Either allowlist your tunnel domain in the service settings, or start the tunnel with <code>--rewrite-host</code>, which rewrites Host to the target address (e.g. <code>127.0.0.1:3000</code>) and strips Origin/Referer: <code>soulink 3000 --rewrite-host</code>. Over the tunnel the page and its assets are same-origin, so neither header is needed.',
      },
      {
        q: 'Does it support WebSocket?',
        a: 'Yes. The tunnel carries a raw byte stream, so WebSocket upgrades pass through transparently with zero configuration.',
      },
      {
        q: 'Can I expose a service on another machine in my LAN?',
        a: 'Yes — logged-in users can point a tunnel at any internal address: <code>soulink http 192.168.1.10:8080</code>. For safety, guest tunnels only allow loopback targets.',
      },
      {
        q: 'Download fails or is slow?',
        a: "The installer falls back to built-in mirrors automatically when GitHub is unreachable, with sha256 verification throughout. You can also pin a mirror: <code>SOULINK_GITHUB_MIRROR=gh-proxy.com</code> (Windows: <code>$env:SOULINK_GITHUB_MIRROR='gh-proxy.com'</code>). On Windows you can also grab the zip from Releases.",
      },
      {
        q: 'What happens when I exceed my quota?',
        a: 'Tunnels are paused once the daily/monthly traffic limit is reached, and resume automatically in the next period. Live usage is visible in the console.',
      },
      {
        q: 'Is my traffic secure?',
        a: 'Traffic is encrypted end to end with HTTPS / wss. Note: TLS terminates at the Tunnel edge, so the operator can technically see the plaintext being relayed — this is true of all relay-based tunneling services (ngrok included). The Tunnel server is not open source at this time; evaluate sensitive use cases accordingly.',
      },
      {
        q: 'Does the domain stay valid?',
        a: 'Guest random domains are reclaimed after 4 hours; custom domains of logged-in users are durable. The client reconnects automatically with exponential backoff and tries to keep the original domain.',
      },
    ],
  },
  footer: {
    tagline: 'Open-source tunneling. One command to go live.',
    links: 'Links',
    github: 'GitHub',
    releases: 'Releases',
    console: 'Console',
    license: 'MIT License',
  },
};
export default en;
