const prefix = 'checkmatey-static-';
const cacheName = prefix + VERSION;

self.addEventListener('install', event => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith(prefix) && key !== cacheName) await caches.delete(key);
    }
    await self.clients.claim();
  })());
});

self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;

  if (request.mode === 'navigate') {
    event.respondWith(fetch(request).catch(() => new Response(`<!DOCTYPE html>
      <html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
      <title>CheckMatey · Offline</title><main>
      <h1>CheckMatey</h1><p>You’re offline. Reconnect to open your checklists.</p>
      <p lang="vi">Bạn đang ngoại tuyến. Hãy kết nối lại để mở danh sách.</p>
      <p><a href="">Try again <span lang="vi">/ Thử lại</span></a></p></main></html>`, {
      status: 503,
      headers: {'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store'}
    })));
    return;
  }

  if (!url.pathname.startsWith('/static/') || url.search !== '?v=' + VERSION ||
      !['style', 'script', 'image', 'manifest'].includes(request.destination)) return;
  event.respondWith((async () => {
    const cached = await caches.match(request, {cacheName}).catch(() => undefined);
    if (cached) return cached;
    const response = await fetch(request);
    if (response.status === 200 && !response.redirected &&
        response.headers.get('X-Checklist-Assets') === VERSION &&
        !response.headers.get('Content-Type')?.startsWith('text/html')) {
      try {
        const cache = await caches.open(cacheName);
        await cache.put(request, response.clone());
      } catch {}
    }
    return response;
  })());
});
