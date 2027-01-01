// Client-side image format capability detection for the global server-side
// image transformer. The server accepts width/height/format query parameters
// on every raster image endpoint; the Web SPA only needs to advertise the
// output format this browser can actually decode.

export type DisplayImageFormat = 'webp' | 'jpeg'

let cached: DisplayImageFormat | null = null

export function preferredImageFormat(): DisplayImageFormat {
  if (cached) return cached
  let format: DisplayImageFormat = 'jpeg'
  if (typeof document !== 'undefined') {
    try {
      const canvas = document.createElement('canvas')
      canvas.width = 1
      canvas.height = 1
      const data = canvas.toDataURL('image/webp')
      if (data.startsWith('data:image/webp')) format = 'webp'
    } catch {
      format = 'jpeg'
    }
  }
  cached = format
  return format
}

// withImageFormat appends format=<supported> to an image URL unless the URL
// already carries an explicit format parameter.
export function withImageFormat(
  url: string,
  format: DisplayImageFormat = preferredImageFormat(),
) {
  if (!url || /[?&]format=/.test(url)) return url
  const sep = url.includes('?') ? '&' : '?'
  return `${url}${sep}format=${format}`
}
