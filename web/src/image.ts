import { t } from './i18n'

// loadImage decodes a picked file through the browser, so anything the browser
// can display (JPEG, PNG, WebP) can be uploaded.
export function loadImage(file: File): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file)
    const image = new Image()
    image.onload = () => {
      URL.revokeObjectURL(url)
      resolve(image)
    }
    image.onerror = () => {
      URL.revokeObjectURL(url)
      reject(new Error(t('无法读取这张图片，请换一张 JPEG 或 PNG')))
    }
    image.src = url
  })
}

// squareJpeg center-crops the picked image and re-encodes it as a small JPEG,
// so the server only ever stores a compact avatar or playlist cover.
export async function squareJpeg(file: File, size = 256): Promise<Blob> {
  const image = await loadImage(file)
  const canvas = document.createElement('canvas')
  canvas.width = size
  canvas.height = size
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error(t('浏览器不支持图片处理'))
  const side = Math.min(image.naturalWidth, image.naturalHeight)
  const sx = (image.naturalWidth - side) / 2
  const sy = (image.naturalHeight - side) / 2
  ctx.drawImage(image, sx, sy, side, side, 0, 0, size, size)
  return new Promise((resolve, reject) => {
    canvas.toBlob(
      (blob) => (blob ? resolve(blob) : reject(new Error(t('无法生成图片')))),
      'image/jpeg',
      0.9,
    )
  })
}
