import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useState,
  useRef,
  type ReactNode,
} from 'react'
import { App, Button, Flex, Input, Modal, Select, Typography, Descriptions, Alert } from 'antd'
import { StarOutlined, StarFilled } from '@ant-design/icons'
import { QUALITY_REASON_KEYS, songQualityText } from './SongQualityTag'
import { ArtistLinks as ArtistLinksView, type ArtistCredit } from './ArtistLinks'
import type { PlayerSong } from './queue'
import type { Playlist, Me } from './types'
import { api } from './api'
import { t, useT } from './i18n'
import { notifySongsSaved } from './saveEvents'
import { navigate } from './router'
import {
  toPlaylistSummary,
  type V1LyricsResponse,
  type V1Page,
  type V1PlaylistDetail,
  type V1PlaylistSummary,
  type V1Song,
} from './v1'

// Admin music helpers used by library maintenance actions (profile/info edits).
export const musicPath = '/api/admin/player/music?kind='
function errorText(err: unknown, fallback = t('操作失败')) {
  return err instanceof Error && err.message ? err.message : fallback
}
function lyricsText(data: V1LyricsResponse) {
  const layers = data.layers ?? []
  const main = layers.find((layer) => layer.kind === 'main') ?? layers[0]
  if (!main) return ''
  const translation = layers.find((layer) => layer.kind === 'translation')
  const translated = new Map((translation?.lines ?? []).map((line) => [line.startMs, line.text]))
  return main.lines
    .map((line, index) => {
      const tr = main.synced
        ? (translated.get(line.startMs) ?? translation?.lines[index]?.text)
        : translation?.lines[index]?.text
      const time = main.synced ? `[${formatLyricTime(line.startMs)}] ` : ''
      return `${time}${line.text}${tr ? `\n  ${tr}` : ''}`
    })
    .filter(Boolean)
    .join('\n')
}
function formatLyricTime(ms: number) {
  const total = Math.max(0, ms) / 1000
  const minutes = Math.floor(total / 60)
  const seconds = (total % 60).toFixed(2).padStart(5, '0')
  return `${String(minutes).padStart(2, '0')}:${seconds}`
}
export const entityPath = (type: 'artist' | 'album', id: string) =>
  `/library?${type}=${encodeURIComponent(id)}`
export function Entity({
  type,
  id,
  name,
}: {
  type: 'artist' | 'album'
  id?: string
  name: string
}) {
  if (!id) return <>{name || '—'}</>
  const href = entityPath(type, id)
  return (
    <a
      className="music-link"
      href={href}
      onClick={(e) => {
        e.stopPropagation()
        if (!e.ctrlKey && !e.metaKey && !e.shiftKey) {
          e.preventDefault()
          navigate(href)
        }
      }}
    >
      {name}
    </a>
  )
}
export function ArtistLinks({
  song,
  fallback,
}: {
  song: ArtistCredit
  fallback?: ReactNode
}) {
  return (
    <ArtistLinksView
      credit={song}
      fallback={fallback}
      render={(artist) => <Entity type="artist" id={artist.id || undefined} name={artist.name} />}
    />
  )
}
export function Credits({ song }: { song: PlayerSong }) {
  return (
    <>
      <ArtistLinks song={song} />
      {song.album && (
        <>
          {' '}
          · <Entity type="album" id={song.albumId} name={song.album} />
        </>
      )}
    </>
  )
}

type State = { stars: Record<string, string> }
type Music = {
  stateError: boolean
  demoMode: boolean
  username: string
  liked: (id: string) => boolean
  star: (s: PlayerSong) => void
  add: (songs: PlayerSong[], create?: boolean) => void
  inspect: (s: PlayerSong, lyrics?: boolean) => void
  refresh: () => void
  version: number
  changed: () => void
}
const Context = createContext<Music | null>(null)
export const useMusic = () => useContext(Context)!
export function Like({ song }: { song: PlayerSong }) {
  const t = useT()
  const m = useMusic(),
    on = m.liked(song.id)
  return (
    <Button
      size="small"
      type="text"
      aria-label={on ? t('取消喜欢') : t('添加到我喜欢')}
      icon={on ? <StarFilled style={{ color: 'var(--accent)' }} /> : <StarOutlined />}
      onClick={(e) => {
        e.stopPropagation()
        m.star(song)
      }}
    />
  )
}

export function MusicProvider({ me, children }: { me: Me; children: ReactNode }) {
  const t = useT()
  const { message, modal } = App.useApp()
  const [stars, setStars] = useState(new Set<string>())
  const [stateError, setStateError] = useState(false)
  const [version, setVersion] = useState(0),
    [batch, setBatch] = useState<string[] | null>(null),
    [choices, setChoices] = useState<Playlist[]>([])
  const [target, setTarget] = useState(''),
    [name, setName] = useState(''),
    [saving, setSaving] = useState(false)
  const aliases = useRef(new Map<string, string>()),
    busy = useRef(new Set<string>()),
    seq = useRef(0)
  const refresh = useCallback(async () => {
    const n = ++seq.current
    try {
      const data = await api<State>('/api/v1/me/stars')
      if (n === seq.current) {
        const stars = data.stars ?? {}
        setStateError(false)
        aliases.current = new Map(Object.entries(stars))
        setStars(new Set(Object.values(stars)))
      }
    } catch {
      if (n === seq.current) {
        setStateError(true)
      }
    }
  }, [])
  useEffect(() => {
    void refresh()
    window.addEventListener('focus', refresh)
    const timer = window.setInterval(refresh, 30000)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener('focus', refresh)
    }
  }, [refresh])
  const changed = () => setVersion((v) => v + 1)
  const liked = (id: string) => stars.has(aliases.current.get(id) || id)
  const star = async (song: PlayerSong) => {
    if (busy.current.has(song.id)) return
    busy.current.add(song.id)
    const on = !liked(song.id)
    const id = aliases.current.get(song.id) || song.id
    try {
      await api(`/api/v1/favorites/songs/${encodeURIComponent(id)}`, {
        method: on ? 'PUT' : 'DELETE',
      })
      aliases.current.set(song.id, id)
      seq.current++
      setStars((old) => {
        const next = new Set(old)
        if (on) next.add(id)
        else next.delete(id)
        return next
      })
      message.success(on ? t('已添加到我喜欢') : t('已取消喜欢'))
      if (on) notifySongsSaved([song.id])
      void refresh()
    } catch (e) {
      message.error(errorText(e))
      void refresh()
    } finally {
      busy.current.delete(song.id)
    }
  }
  const add = async (songs: PlayerSong[], create = false) => {
    const ids = songs
      .filter((s) => s.source !== 'hint')
      .map((s) => aliases.current.get(s.id) || s.id)
    if (ids.length > 20000) {
      message.warning(t('一次最多添加 20000 首'))
      return
    }
    try {
      let lists: Playlist[] = []
      if (!create) {
        const page = await api<V1Page<V1PlaylistSummary>>('/api/v1/playlists?limit=200')
        lists = (page.items ?? []).map(toPlaylistSummary)
      }
      setChoices(lists)
      setName('')
      setTarget(lists[0]?.id || '')
      setBatch(ids)
    } catch (e) {
      message.error(errorText(e))
    }
  }
  async function save() {
    if (!batch || saving) return
    setSaving(true)
    try {
      let result: V1PlaylistDetail
      if (target) {
        result = await api<V1PlaylistDetail>(
          `/api/v1/playlists/${encodeURIComponent(target)}/entries`,
          {
            method: 'POST',
            body: JSON.stringify({ songIds: batch, position: 'top' }),
          },
        )
        message.success(t('已更新「{0}」', result.name))
      } else {
        result = await api<V1PlaylistDetail>('/api/v1/playlists', {
          method: 'POST',
          body: JSON.stringify({ name: name.trim(), songIds: batch }),
        })
        message.success(t('已创建「{0}」', result.name))
      }
      setBatch(null)
      changed()
      notifySongsSaved(batch)
      if (!batch.length) navigate('/playlists?id=' + result.id)
    } catch (e) {
      message.error(errorText(e))
      void refresh()
    } finally {
      setSaving(false)
    }
  }
  async function inspect(s: PlayerSong, lyrics = false) {
    try {
      const id = encodeURIComponent(s.id)
      if (lyrics) {
        const data = await api<V1LyricsResponse>(`/api/v1/songs/${id}/lyrics`)
        modal.info({
          title: s.title,
          content: (
            <pre style={{ whiteSpace: 'pre-wrap', maxHeight: '60vh', overflow: 'auto' }}>
              {lyricsText(data) || t('暂无歌词')}
            </pre>
          ),
        })
        return
      }
      const detail = s.local ? await api<V1Song>(`/api/v1/songs/${id}`) : null
      const rows = [
        [t('歌曲 ID'), s.id],
        [t('歌手'), s.artist],
        [t('专辑'), s.album],
        [t('来源'), detail?.source || s.source],
        [t('年份'), detail?.year],
        [t('格式'), detail?.suffix],
        [t('编码'), detail?.codec],
        [t('采样率'), detail?.sampleRate && `${detail.sampleRate} Hz`],
        [t('位深'), detail?.bitDepth && `${detail.bitDepth} bit`],
        [t('码率'), detail?.bitRate && `${detail.bitRate} kbps`],
        [t('声道'), detail?.channels],
        [t('大小'), detail?.size && `${(detail.size / 1048576).toFixed(2)} MB`],
        [
          t('音频质检'),
          detail?.quality
            ? `${t(songQualityText(detail.quality))}${
                detail.quality.cutoffHz
                  ? ` · ${t('截止 {0} kHz', (detail.quality.cutoffHz / 1000).toFixed(1))}`
                  : ''
              }`
            : '',
        ],
        [
          t('质检说明'),
          detail?.quality?.reasons
            ?.map((reason) => t(QUALITY_REASON_KEYS[reason] ?? reason))
            .join('；'),
        ],
      ]
      const originUrl = s.originUrl || ''
      modal.info({
        title: s.title,
        width: 540,
        content: (
          <>
            <Descriptions
              size="small"
              column={1}
              items={rows
                .filter((r) => r[1])
                .map(([label, value]) => ({
                  key: String(label),
                  label,
                  children: (
                    <Typography.Text style={{ overflowWrap: 'anywhere' }}>{value}</Typography.Text>
                  ),
                }))}
            />
            {originUrl && (
              <a href={originUrl} target="_blank" rel="noreferrer">
                {t('打开原始链接')}
              </a>
            )}
          </>
        ),
      })
    } catch (e) {
      message.error(errorText(e))
    }
  }
  return (
    <Context.Provider
      value={{
        demoMode: me.demoMode,
        username: me.username,
        stateError,
        liked,
        star,
        add,
        refresh,
        inspect,
        version,
        changed,
      }}
    >
      {children}
      <Modal
        title={batch?.length ? t('添加到歌单 · {0} 首', batch.length) : t('新建歌单')}
        open={batch !== null}
        onCancel={() => setBatch(null)}
        onOk={save}
        confirmLoading={saving}
        okText={target ? t('添加') : t('新建')}
        cancelText={t('取消')}
        okButtonProps={{ disabled: !target && !name.trim() }}
      >
        <Flex vertical gap={12}>
          {choices.length > 0 && (
            <Select
              aria-label={t('选择歌单')}
              value={target}
              onChange={setTarget}
              options={[
                { value: '', label: t('＋ 新建歌单') },
                ...choices.map((p) => ({ value: p.id, label: t('{0} · {1} 首', p.name, p.songCount) })),
              ]}
            />
          )}
          {!target && (
            <Input
              placeholder={t('歌单名称')}
              maxLength={100}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          )}
          {!!batch?.length && (
            <Typography.Text type="secondary">
              {t('重复歌曲将自动跳过。选中的歌曲会尝试下载到共享曲库。')}
            </Typography.Text>
          )}
        </Flex>
      </Modal>
    </Context.Provider>
  )
}

export function ReadOnlyNotice() {
  const t = useT()
  const m = useMusic()
  if (!m.stateError) return null
  return (
    <Alert
      type="warning"
      message={t('无法读取收藏状态')}
      action={<Button onClick={m.refresh}>{t('重试')}</Button>}
    />
  )
}
