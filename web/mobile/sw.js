// Caches the app shell so the PWA installs and opens without a network, and
// shows the notifications Larik Desktop pushes. Session data is never cached.
const CACHE = 'larik-mobile-v9';
const ICONS = ['larik', 'laptop', 'server', 'mac-studio', 'monitor', 'square-terminal', 'terminal', 'check',
  'chevron-down', 'x', 'layout-grid', 'circle-dot', 'activity', 'rotate-ccw', 'unplug', 'maximize-2', 'minimize-2'].map(n => `icons/${n}.svg`);
const SHELL = ['./', 'index.html', 'styles.css', 'app.js', 'api.js', 'mock.js', 'manifest.json', 'icon.svg', 'icon-180.png',
  'icon-192.png', 'icon-512.png', 'icons/brands/claude.svg', 'icons/brands/openai.svg', ...ICONS,
  'term.js', 'fonts/JetBrainsMono-Regular.ttf', 'fonts/JetBrainsMono-Bold.ttf',
  'vendor/wterm/dom/src/terminal.css', 'vendor/wterm/ghostty/wasm/ghostty-vt.wasm'];
// The vendored wterm modules are cached as they load (network first, below).

self.addEventListener('install', e => {
  e.waitUntil(caches.open(CACHE).then(c => c.addAll(SHELL)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', e => {
  e.waitUntil(caches.keys()
    .then(keys => Promise.all(keys.filter(k => k !== CACHE).map(k => caches.delete(k))))
    .then(() => self.clients.claim()));
});

// Network first, so a fresh build shows at once; the cache answers offline.
self.addEventListener('fetch', e => {
  const req = e.request;
  // Session data and streams always go to the server, never the cache.
  if (req.method !== 'GET' || new URL(req.url).pathname.includes('/api/')) return;
  // no-cache: ask the server every time (it answers 304 when unchanged), so
  // the browser's own cache never serves a stale file next to fresh ones.
  e.respondWith(fetch(req, { cache: 'no-cache' }).then(res => {
    if (res.ok && new URL(req.url).origin === location.origin) {
      const copy = res.clone();
      caches.open(CACHE).then(c => c.put(req, copy));
    }
    return res;
  }).catch(() => caches.match(req).then(r => r || caches.match('index.html'))));
});

// A push from Larik Desktop (internal/desktop/phone_push.go): a program that
// waits on the user, or finished. One notification per session: a newer one
// replaces it.
self.addEventListener('push', e => {
  let n = {};
  try { n = e.data ? e.data.json() : {}; } catch {}
  const url = new URL(n.sid ? `./#/pane/${encodeURIComponent(n.machine || '')}/${n.sid}` : './#/', self.registration.scope).href;
  e.waitUntil(self.registration.showNotification(n.title || 'Larik', {
    body: n.body || '', tag: n.sid || 'larik', renotify: true, icon: 'icon-192.png', data: { url },
  }));
});

// Tapping it opens the session: in the open app, or in a new window.
self.addEventListener('notificationclick', e => {
  e.notification.close();
  const url = e.notification.data?.url || self.registration.scope;
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(list => {
    const c = list[0];
    if (c) {
      c.postMessage({ type: 'open', url });
      return c.focus();
    }
    return self.clients.openWindow(url);
  }));
});
