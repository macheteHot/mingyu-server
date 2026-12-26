import { useEffect, useState } from 'react'
import {
  Alert,
  App,
  Button,
  Checkbox,
  Flex,
  Input,
  InputNumber,
  Modal,
  Progress,
  Select,
  Typography,
} from 'antd'
import { api } from './api'
import { entityPath, musicPath } from './Music'
import {navigate} from './router'
import { libraryQueue, type PlayerSong } from './player'
import { useT } from './i18n'

export function ArtistProfile({
  artist,
  refresh,
}: {
  artist: { id: string; bio?: string; aliases?: string }
  refresh: () => void
}) {
  const t = useT()
  const [open, setOpen] = useState(false),
    [bio, setBio] = useState(''),
    [aliases, setAliases] = useState('')
  const { message } = App.useApp()
  async function save() {
    try {
      await api(musicPath + 'profile&id=' + encodeURIComponent(artist.id), {
        method: 'PUT',
        body: JSON.stringify({ bio, aliases }),
      })
      setOpen(false)
      refresh()
    } catch (e) {
      message.error(String(e))
    }
  }
  return (
    <>
      <Button
        onClick={() => {
          setBio(artist.bio || '')
          setAliases(artist.aliases || '')
          setOpen(true)
        }}
      >
        {t('编辑资料')}
      </Button>
      <Modal
        title={t('歌手资料')}
        open={open}
        onOk={save}
        onCancel={() => setOpen(false)}
        okText={t('保存')}
        cancelText={t('取消')}
      >
        <Flex vertical gap={10}>
          <Input
            value={aliases}
            onChange={(e) => setAliases(e.target.value)}
            placeholder={t('别名（可用于搜索）')}
            maxLength={250}
          />
          <Input.TextArea
            maxLength={3000}
            rows={6}
            placeholder={t('歌手简介')}
            value={bio}
            onChange={(e) => setBio(e.target.value)}
          />
        </Flex>
      </Modal>
    </>
  )
}

type Target = { id: string; name: string; artist?: string }
type Props = { picked?: PlayerSong[]; kind?: 'artist' | 'album'; id?: string; refresh: () => void }
export function BulkEdit({ picked, kind, id, refresh }: Props) {
  const t = useT()
  const [songs, setSongs] = useState<PlayerSong[]>([]),
    [artist, setArtist] = useState(''),
    [album, setAlbum] = useState(''),
    [year, setYear] = useState<number | null>(null)
  const [target, setTarget] = useState<Target>(),
    [options, setOptions] = useState<Target[]>([]),
    [query, setQuery] = useState('')
  const [running, run] = useState(false),
    [progress, setProgress] = useState(0),
    [confirm, setConfirm] = useState(false),
    [unlock, setUnlock] = useState(false)
  const { message, modal } = App.useApp()
  const title = kind === 'album' ? t('合并专辑') : kind === 'artist' ? t('合并歌手') : t('批量编辑')
  useEffect(() => {
    if (!kind || !songs.length) return
    const c = new AbortController()
    const timer = window.setTimeout(() => {
      api<{ artists: Target[]; albums: Target[] }>(
        `/api/admin/library/browse?kind=${kind}s&q=${encodeURIComponent(query)}`,
        { signal: c.signal },
      )
        .then((r) =>
          setOptions((kind === 'album' ? r.albums : r.artists).filter((x) => x.id !== id)),
        )
        .catch(() => {
          if (!c.signal.aborted) message.error(t('无法读取合并目标'))
        })
    }, 250)
    return () => {
      c.abort()
      clearTimeout(timer)
    }
  }, [songs, kind, id, query, message])
  async function open() {
    try {
      const list = picked || (await libraryQueue({ [kind!]: id! }))
      if (!list.length) {
        message.warning(t('没有可编辑的歌曲'))
        return
      }
      setArtist('')
      setAlbum('')
      setYear(null)
      setTarget(undefined)
      setQuery('')
      setUnlock(false)
      setConfirm(false)
      setProgress(0)
      setSongs(list)
    } catch (e) {
      message.error(String(e))
    }
  }
  async function save() {
    if (!confirm || running) return
    run(true)
    const failures: string[] = []
    let skipped = 0
    for (const [index, s] of songs.entries()) {
      const path = '/api/admin/library/track?id=' + encodeURIComponent(s.id)
      const write = (body: object) => api(path, { method: 'PUT', body: JSON.stringify(body) })
      try {
        const { song } = await api<{ song: PlayerSong & { locked: boolean } }>(
          musicPath + 'info&id=' + encodeURIComponent(s.id),
        )
        if (kind && (kind === 'artist' ? song.artistId : song.albumId) !== id) {
          skipped++
          continue
        }
        if (song.locked && !unlock) {
          skipped++
          continue
        }
        const body =
          kind === 'artist'
            ? {
                artist: target!.name,
                albumArtist: song.artist === song.albumArtist ? target!.name : undefined,
              }
            : kind === 'album'
              ? { album: target!.name, albumArtist: target!.artist }
              : {
                  artist: artist.trim() || undefined,
                  album: album.trim() || undefined,
                  year: year ?? undefined,
                }
        await write({ ...body, includeLocked: unlock })
      } catch (e) {
        failures.push(s.title + '：' + String(e))
      } finally {
        setProgress(index + 1)
      }
    }
    run(false)
    setSongs([])
    if (kind && target && !skipped && !failures.length) navigate(entityPath(kind, target.id))
    else refresh()
    modal.info({
      title: t('完成 {0} 首处理 · 跳过 {1} 首 · {2} 个错误', songs.length, skipped, failures.length),
      content: failures.slice(0, 15).map((s, i) => <p key={i}>{s}</p>),
    })
  }
  return (
    <>
      <Button onClick={open}>{title}</Button>
      <Modal
        open={songs.length > 0}
        title={t('{0} · {1} 首', title, songs.length)}
        closable={!running}
        maskClosable={!running}
        onCancel={() => {
          if (!running) setSongs([])
        }}
        onOk={save}
        okText={t('确认写入')}
        cancelText={t('取消')}
        confirmLoading={running}
        cancelButtonProps={{ disabled: running }}
        okButtonProps={{
          disabled: !confirm || (kind ? !target : !artist.trim() && !album.trim() && year === null),
        }}
      >
        <Flex vertical gap={12}>
          <Alert
            type="warning"
            message={t('修改音频文件标签并重新索引，成功后自动锁定。保留歌曲 ID、歌单和收藏。按首保存，已完成的修改不会自动撤销。')}
          />
          <div style={{ maxHeight: 135, overflow: 'auto' }}>
            {songs.map((s) => (
              <div key={s.id}>
                {s.title} · {s.artist} · {s.album}
              </div>
            ))}
          </div>
          {kind ? (
            <>
              <Typography.Text>
                {t('将当前{0}下的全部歌曲归入：', kind === 'album' ? t('专辑') : t('歌手'))}
              </Typography.Text>
              <Select
                disabled={running}
                showSearch
                filterOption={false}
                onSearch={setQuery}
                placeholder={t('搜索合并目标')}
                value={target?.id}
                onChange={(value) => setTarget(options.find((o) => o.id === value))}
                options={options.map((o) => ({
                  value: o.id,
                  label: o.name + (o.artist ? ' · ' + o.artist : ''),
                }))}
              />
            </>
          ) : (
            <>
              <Input
                disabled={running}
                placeholder={t('歌手（留空不改）')}
                value={artist}
                onChange={(e) => setArtist(e.target.value)}
              />
              <Input
                disabled={running}
                placeholder={t('专辑（留空不改）')}
                value={album}
                onChange={(e) => setAlbum(e.target.value)}
              />
              <InputNumber
                disabled={running}
                style={{ width: '100%' }}
                placeholder={t('年份（留空不改）')}
                min={1}
                max={2100}
                precision={0}
                value={year}
                onChange={setYear}
              />
            </>
          )}
          <Checkbox
            disabled={running}
            checked={unlock}
            onChange={(e) => {
              setUnlock(e.target.checked)
              setConfirm(false)
            }}
          >
            {t('同时修改已锁定的歌曲并保持锁定（默认跳过）')}
          </Checkbox>
          <Checkbox
            disabled={running}
            checked={confirm}
            onChange={(e) => setConfirm(e.target.checked)}
          >
            {t('已核对曲目，确认写入共享曲库')}
          </Checkbox>
          {running && <Progress percent={Math.round((progress / songs.length) * 100)} />}
        </Flex>
      </Modal>
    </>
  )
}
