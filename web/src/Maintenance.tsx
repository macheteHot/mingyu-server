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
  Upload,
} from 'antd'
import { EditOutlined, UploadOutlined } from '@ant-design/icons'
import { api } from './api'
import { entityPath, musicPath } from './Music'
import {navigate} from './router'
import { libraryQueue, type PlayerSong } from './player'
import { squareJpeg } from './image'
import { coverUrl } from './v1'
import { ResponsiveImg } from './ResponsiveImg'
import { useT } from './i18n'

export function ArtistProfile({
  artist,
  refresh,
  size,
  iconOnly,
}: {
  artist: { id: string; name: string; cover?: string; bio?: string; aliases?: string }
  refresh: () => void
  size?: 'small' | 'middle' | 'large'
  iconOnly?: boolean
}) {
  const t = useT()
  const [open, setOpen] = useState(false),
    [name, setName] = useState(''),
    [bio, setBio] = useState(''),
    [aliases, setAliases] = useState('')
  const [coverFile, setCoverFile] = useState<File | null>(null)
  const [preview, setPreview] = useState('')
  const [saving, setSaving] = useState(false)
  const { message } = App.useApp()

  useEffect(() => {
    if (!preview) return
    return () => URL.revokeObjectURL(preview)
  }, [preview])

  async function save() {
    if (saving) return
    const nextName = name.trim()
    if (!nextName) {
      message.error(t('歌手名不能为空'))
      return
    }
    setSaving(true)
    try {
      await api(musicPath + 'profile&id=' + encodeURIComponent(artist.id), {
        method: 'PUT',
        body: JSON.stringify({ name: nextName, bio, aliases }),
      })
      if (coverFile) {
        const blob = await squareJpeg(coverFile, 600)
        const form = new FormData()
        form.append('cover', blob, 'cover.jpg')
        await api(`/api/admin/library/artist/cover?id=${encodeURIComponent(artist.id)}`, {
          method: 'PUT',
          body: form,
        })
      }
      message.success(t('已保存'))
      setOpen(false)
      refresh()
    } catch (e) {
      message.error(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  const letter = (artist.name || '?').trim().slice(0, 1).toUpperCase()
  return (
    <>
      <Button
        size={size}
        type={iconOnly ? 'text' : 'default'}
        icon={iconOnly ? <EditOutlined /> : undefined}
        aria-label={t('编辑资料')}
        title={t('编辑资料')}
        style={iconOnly ? { width: 22, height: 22, minWidth: 22, padding: 0 } : undefined}
        onClick={() => {
          setName(artist.name || '')
          setBio(artist.bio || '')
          setAliases(artist.aliases || '')
          setCoverFile(null)
          setPreview('')
          setOpen(true)
        }}
      >
        {iconOnly ? null : t('编辑资料')}
      </Button>
      <Modal
        title={t('歌手资料')}
        open={open}
        onOk={() => void save()}
        onCancel={() => {
          if (!saving) setOpen(false)
        }}
        confirmLoading={saving}
        okText={t('保存')}
        cancelText={t('取消')}
        cancelButtonProps={{ disabled: saving }}
        destroyOnHidden
      >
        <Flex vertical gap={12}>
          <Flex align="center" gap={14}>
            {preview || artist.cover ? (
              <ResponsiveImg
                className="cover cover-md"
                style={{ borderRadius: '50%' }}
                src={preview || coverUrl(artist.cover)}
                alt=""
              />
            ) : (
              <div
                className="cover cover-md cover-placeholder"
                style={{ borderRadius: '50%' }}
              >
                {letter}
              </div>
            )}
            <Flex gap={8} wrap>
              <Upload
                accept="image/jpeg,image/png,image/webp"
                showUploadList={false}
                disabled={saving}
                beforeUpload={(file) => {
                  setCoverFile(file)
                  setPreview(URL.createObjectURL(file))
                  return false
                }}
              >
                <Button size="small" icon={<UploadOutlined />} disabled={saving}>
                  {t(artist.cover ? '更换头像' : '上传头像')}
                </Button>
              </Upload>
            </Flex>
          </Flex>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('歌手名（真名）')}
            maxLength={200}
          />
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
type Props = {
  picked?: PlayerSong[]
  kind?: 'artist' | 'album'
  id?: string
  refresh: () => void
  stay?: boolean
  size?: 'small' | 'middle' | 'large'
}
export function BulkEdit({ picked, kind, id, refresh, stay, size }: Props) {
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
    if (kind && target && target.id === id) {
      message.error(t('不能合并到自身'))
      return
    }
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
    if (!stay && kind && target && !skipped && !failures.length) navigate(entityPath(kind, target.id))
    else refresh()
    modal.info({
      title: t('完成 {0} 首处理 · 跳过 {1} 首 · {2} 个错误', songs.length, skipped, failures.length),
      content: failures.slice(0, 15).map((s, i) => <p key={i}>{s}</p>),
    })
  }
  const mergeOptions = kind && id ? options.filter((o) => o.id !== id) : options
  return (
    <>
      <Button size={size} onClick={open}>
        {title}
      </Button>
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
            message={t('仅修改曲库数据库，保留原音频文件，成功后自动锁定。保留歌曲 ID、歌单和收藏。按首保存，已完成的修改不会自动撤销。')}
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
                onChange={(value) =>
                  setTarget(mergeOptions.find((o) => o.id === value && o.id !== id))
                }
                options={mergeOptions.map((o) => ({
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
