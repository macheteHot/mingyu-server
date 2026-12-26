// Keep the authenticated application network-only. A self-contained fallback
// works even after logout without storing HTML, API responses or media.
const pages = new Set([
  '/',
  '/overview',
  '/library',
  '/playlists',
  '/search',
  '/help',
  '/profile',
  '/users',
  '/lyrics',
  '/sources',
  '/plugins',
  '/ai',
  '/clean',
])

self.addEventListener('activate', (event) => event.waitUntil(self.clients.claim()))

self.addEventListener('fetch', (event) => {
  const request = event.request
  if (request.mode !== 'navigate' || request.method !== 'GET') return
  const url = new URL(request.url)
  if (url.origin !== self.location.origin || !pages.has(url.pathname)) return
  event.respondWith(
    fetch(request).catch(
      () =>
        new Response(
          `<!doctype html>
    <html lang="zh-CN"><head><meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>连接中断 · Mingyu</title><style>
    body{background:#0c1016;color:#edf3f9;font:16px/1.7 system-ui,sans-serif;display:grid;place-items:center;min-height:100dvh;margin:0}
    main{max-width:24rem;padding:2rem}strong{color:#61e5c1}h1{font-size:1.6rem}p{color:#a0afc2}
    a{display:inline-block;color:#06251f;background:#61e5c1;font-weight:bold;text-decoration:none;border-radius:2rem;padding:.5rem 1.4rem}
    </style></head><body><main><strong>Mingyu</strong><h1>暂时无法连接音乐服务器</h1>
    <p>搜索和播放需要网络连接。请检查设备网络和服务器状态，然后重新打开此页。</p>
    <a href="">重新连接</a></main></body></html>`,
          {
            headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' },
          },
        ),
    ),
  )
})
