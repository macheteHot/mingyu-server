// Responsive image sizing helpers. Image format negotiation is handled by the
// browser's Accept header on <img> requests and by an explicit Accept header on
// fetch() image requests, with the server using width/height/format query
// parameters and an Accept fallback.

// Quantized target pixel widths used for responsive image requests. Keeping
// sizes in fixed buckets gives high cache-hit rates across slightly different
// layouts and devices instead of creating a new variant for every pixel size.
const IMAGE_SIZE_BUCKETS = [
  32, 48, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 640,
  768, 896, 1024, 1280, 1536, 2048, 3072, 4096,
]

export function imagePixelBucket(cssPx: number, dpr?: number) {
  const ratio =
    dpr ?? (typeof window !== 'undefined' ? Math.min(Math.max(window.devicePixelRatio || 1, 1), 3) : 1)
  const target = cssPx * ratio
  for (const bucket of IMAGE_SIZE_BUCKETS) {
    if (bucket >= target) return bucket
  }
  return IMAGE_SIZE_BUCKETS[IMAGE_SIZE_BUCKETS.length - 1]
}

export function responsiveImageSize(cssWidth: number, cssHeight: number) {
  return {
    width: imagePixelBucket(cssWidth),
    height: imagePixelBucket(cssHeight),
  }
}

export function withImageSize(url: string, width?: number, height?: number) {
  if (!url || url.startsWith('blob:') || url.startsWith('data:')) return url
  const qIndex = url.indexOf('?')
  const base = qIndex >= 0 ? url.slice(0, qIndex) : url
  const params = new URLSearchParams(qIndex >= 0 ? url.slice(qIndex + 1) : '')
  if (width && width > 0) params.set('width', String(Math.min(4096, Math.max(1, Math.round(width)))))
  if (height && height > 0) params.set('height', String(Math.min(4096, Math.max(1, Math.round(height)))))
  const query = params.toString()
  return query ? `${base}?${query}` : base
}
