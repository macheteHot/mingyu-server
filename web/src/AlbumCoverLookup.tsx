import { useRef, useState } from 'react'
import { Alert, App, Button, Flex, Modal, Spin, Tag, Typography } from 'antd'
import { CheckCircleFilled, PictureOutlined, SearchOutlined } from '@ant-design/icons'
import { api } from './api'
import { withImageFormat } from './imageFormat'
import { useT } from './i18n'

type Candidate = {
  source: string
  sourceLabel: string
  title?: string
  artist?: string
  album?: string
  year?: number
}

type Preview = {
  token: string
  albumId: string
  albumName: string
  artistName: string
  candidates: Candidate[]
}

function candidateUrl(token: string, index: number) {
  return withImageFormat(
    `/api/admin/library/album/cover/candidate?token=${encodeURIComponent(token)}&index=${index}`,
  )
}

function CoverCard({
  token,
  index,
  candidate,
  albumName,
  selected,
  onSelect,
}: {
  token: string
  index: number
  candidate: Candidate
  albumName: string
  selected: boolean
  onSelect: () => void
}) {
  const t = useT()
  const [failed, setFailed] = useState(false)
  const meta = [
    candidate.artist || '',
    candidate.year ? String(candidate.year) : '',
    candidate.album || albumName,
  ]
    .filter(Boolean)
    .join(' · ')
  return (
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      className={`clean-preview-card${selected ? ' selected' : ''}`}
      onClick={onSelect}
    >
      <span className="clean-preview-cover">
        {failed ? (
          <span className="clean-preview-cover-fallback">
            <PictureOutlined />
          </span>
        ) : (
          <img
            src={candidateUrl(token, index)}
            alt=""
            loading="lazy"
            onError={() => setFailed(true)}
          />
        )}
      </span>
      <span className="clean-preview-body">
        <span className="clean-preview-tags">
          <Tag color="blue" style={{ margin: 0 }}>
            {candidate.sourceLabel || candidate.source}
          </Tag>
        </span>
        <strong className="clean-preview-title">{albumName}</strong>
        <span className="clean-preview-meta">{meta || '—'}</span>
        {candidate.title ? (
          <span className="clean-preview-details">{t('关联曲目: {0}', candidate.title)}</span>
        ) : null}
      </span>
      {selected ? <CheckCircleFilled className="clean-preview-check" /> : null}
    </button>
  )
}

export function AlbumCoverLookup({
  album,
  name,
  artist,
  onApplied,
  size,
  overlay,
}: {
  album: { id: string; name: string; artist: string }
  name?: string
  artist?: string
  onApplied: () => void
  size?: 'small' | 'middle' | 'large'
  overlay?: boolean
}) {
  const t = useT()
  const { message } = App.useApp()
  const [open, setOpen] = useState(false)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [preview, setPreview] = useState<Preview | null>(null)
  const [choice, setChoice] = useState<number | null>(null)
  const [error, setError] = useState('')
  const seq = useRef(0)

  const close = () => {
    seq.current++
    setOpen(false)
    setLoading(false)
    setSaving(false)
    setPreview(null)
    setChoice(null)
    setError('')
  }

  const lookup = async () => {
    const id = ++seq.current
    setOpen(true)
    setLoading(true)
    setPreview(null)
    setChoice(null)
    setError('')
    try {
      const res = await api<{ ok: boolean; preview?: Preview; error?: string }>(
        '/api/admin/library/album/cover/search',
        {
          method: 'POST',
          body: JSON.stringify({ id: album.id, name: name?.trim(), artist: artist?.trim() }),
        },
      )
      if (id !== seq.current) return
      if (!res.ok || !res.preview) {
        throw new Error(res.error || t('没有找到可用的专辑封面'))
      }
      const candidates = res.preview.candidates || []
      setPreview({ ...res.preview, candidates })
      setChoice(candidates.length === 1 ? 0 : null)
    } catch (err) {
      if (id === seq.current) {
        setError(err instanceof Error ? err.message : t('没有找到可用的专辑封面'))
      }
    } finally {
      if (id === seq.current) setLoading(false)
    }
  }

  const apply = async () => {
    if (!preview || saving) return
    if (choice === null) {
      setError(t('请选择一张封面'))
      return
    }
    setSaving(true)
    setError('')
    try {
      const res = await api<{ ok: boolean; error?: string }>(
        '/api/admin/library/album/cover/apply',
        {
          method: 'POST',
          body: JSON.stringify({ id: album.id, token: preview.token, selection: choice }),
        },
      )
      if (!res.ok) {
        throw new Error(res.error || t('写入封面失败'))
      }
      message.success(t('专辑封面已更新'))
      seq.current++
      setOpen(false)
      setSaving(false)
      setPreview(null)
      setChoice(null)
      onApplied()
    } catch (err) {
      setError(err instanceof Error ? err.message : t('写入封面失败'))
      setSaving(false)
    }
  }

  const busy = loading || saving
  return (
    <>
      {overlay ? (
        <button
          type="button"
          className="artist-avatar-hover-btn"
          onClick={() => void lookup()}
          disabled={busy}
        >
          <SearchOutlined />
          <span>{t('查找')}</span>
        </button>
      ) : (
        <Button size={size} icon={<PictureOutlined />} onClick={() => void lookup()} disabled={busy}>
          {t('查找封面')}
        </Button>
      )}
      <Modal
        title={t('查找专辑封面: {0}', name?.trim() || album.name)}
        open={open}
        onCancel={() => {
          if (!saving) close()
        }}
        onOk={() => void apply()}
        confirmLoading={saving}
        okText={t('写入封面')}
        cancelText={t('取消')}
        cancelButtonProps={{ disabled: saving }}
        maskClosable={!busy}
        closable={!saving}
        okButtonProps={{ disabled: loading || saving || !preview || choice === null }}
        width={760}
        destroyOnHidden
      >
        {loading ? (
          <Flex vertical align="center" gap={12} style={{ padding: '28px 0' }}>
            <Spin />
            <Typography.Text type="secondary">{t('正在获取插件封面…')}</Typography.Text>
          </Flex>
        ) : preview ? (
          <>
            {preview.candidates.length > 1 && choice === null ? (
              <Alert
                type="warning"
                showIcon
                message={t('返回了多个封面，请手动选择要写入的图片。')}
                style={{ marginBottom: 12 }}
              />
            ) : null}
            <div className="clean-preview-grid" role="radiogroup" aria-label={t('选择一张封面')}>
              {preview.candidates.map((candidate, index) => (
                <CoverCard
                  key={`${candidate.source}:${index}`}
                  token={preview.token}
                  index={index}
                  candidate={candidate}
                  albumName={preview.albumName || album.name}
                  selected={choice === index}
                  onSelect={() => setChoice(index)}
                />
              ))}
            </div>
          </>
        ) : null}
        {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
      </Modal>
    </>
  )
}
