import { useLayoutEffect, useRef, useState, type ImgHTMLAttributes } from 'react'
import { responsiveImageSize, withImageSize } from './imageFormat'

type Props = ImgHTMLAttributes<HTMLImageElement> & {
  src?: string
}

// ResponsiveImg measures its rendered CSS box (before paint) and requests the
// server-side image transformer at the matching device-pixel size. This keeps
// covers/thumbnails small without each call site hardcoding layout sizes.
export function ResponsiveImg({ src, ...rest }: Props) {
  const ref = useRef<HTMLImageElement | null>(null)
  const [size, setSize] = useState<{ width: number; height: number } | null>(null)

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const update = () => {
      const rect = el.getBoundingClientRect()
      if (rect.width <= 0 || rect.height <= 0) return
      const next = responsiveImageSize(rect.width, rect.height)
      setSize((prev) =>
        prev && prev.width === next.width && prev.height === next.height ? prev : next,
      )
    }
    update()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(update)
    observer.observe(el)
    return () => observer.disconnect()
  }, [])

  // Wait for the layout measurement before setting src so the first network
  // request already uses the right dimensions instead of downloading the full
  // image first.
  const resolvedSrc = src ? (size ? withImageSize(src, size.width, size.height) : undefined) : undefined
  return <img ref={ref} {...rest} src={resolvedSrc} />
}
