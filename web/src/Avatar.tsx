import { Avatar as AntAvatar } from 'antd'
import { responsiveImageSize, withImageSize } from './imageFormat'
import { palette } from './theme'
import type { Me } from './types'

type Props = {
  me: Me
  size?: number
}

export default function Avatar({ me, size = 36 }: Props) {
  if (me.hasAvatar) {
    const pixels = responsiveImageSize(size, size)
    return (
      <AntAvatar
        size={size}
        src={withImageSize(`/api/v1/me/avatar?v=${me.avatarVersion}`, pixels.width, pixels.height)}
        alt={me.username}
      />
    )
  }
  const initial = Array.from(me.username.trim())[0] ?? '?'
  return (
    <AntAvatar
      size={size}
      aria-hidden="true"
      style={{
        background: '#12323a',
        color: palette.accent,
        border: '1px solid #26535b',
        fontWeight: 600,
      }}
    >
      {initial.toUpperCase()}
    </AntAvatar>
  )
}
