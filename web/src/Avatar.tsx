import { Avatar as AntAvatar } from 'antd'
import { palette } from './theme'
import type { Me } from './types'

type Props = {
  me: Me
  size?: number
}

export default function Avatar({ me, size = 36 }: Props) {
  if (me.hasAvatar) {
    return (
      <AntAvatar
        size={size}
        src={`/api/v1/me/avatar?v=${me.avatarVersion}`}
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
        background: '#23362c',
        color: palette.accent,
        border: '1px solid #335443',
        fontWeight: 600,
      }}
    >
      {initial.toUpperCase()}
    </AntAvatar>
  )
}
