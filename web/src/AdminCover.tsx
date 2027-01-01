import { useEffect, useState } from 'react'
import { coverUrl } from './v1'
import { ResponsiveImg } from './ResponsiveImg'

export function AdminCover({
  id,
  label,
  version,
}: {
  id?: string
  label?: string
  version: number
}) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [id, version])
  const letter = (label || '?').trim().slice(0, 1).toUpperCase()
  if (!id || failed) {
    return <div className="cover cover-placeholder">{letter}</div>
  }
  return (
    <ResponsiveImg
      className="cover"
      src={coverUrl(id, version)}
      alt=""
      loading="lazy"
      onError={() => setFailed(true)}
    />
  )
}
