import { useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Button, Drawer, Flex, Input, Slider, Space, Tag, Typography, Upload } from 'antd'
import { InboxOutlined, PauseCircleOutlined, PlayCircleOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { SungLine, uniformTiming, type WordLine } from './PlayerLyrics'
import { usePlayer, useClock, type PlayerSong } from './player'
import { t, useT } from './i18n'

type UploadTrack = {
  id: string
  title: string
  artist: string
  album: string
  duration: number
}

type LrcLine = {
  start: number
  text: string
}

type LoadedFile = {
  words?: WordLine[]
  raw: string
  name: string
  size: number
  encoding: string
  /** Converted LRC that will be stored; 与预览一致。 */
  lrc: string
  format: string
  synced: boolean
  lines: LrcLine[]
}

type ParseResponse = {
  words?: WordLine[]
  format: string
  synced: boolean
  lrc: string
  lines: { start: number; value: string }[]
}

type Props = {
  track: UploadTrack
  onCancel: () => void
  onUploaded: (message: string) => void
}

const maxLrcBytes = 4 << 20

function formatClock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '0:00'
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

// decodeLrc handles the common case of a GBK file saved on a Chinese Windows
// machine. TextDecoder strips a UTF-8 BOM on its own.
async function decodeLrc(file: File): Promise<{ text: string; encoding: string }> {
  const buf = await file.arrayBuffer()
  try {
    return { text: new TextDecoder('utf-8', { fatal: true }).decode(buf), encoding: 'UTF-8' }
  } catch {
    // Not valid UTF-8: try the usual Chinese encoding.
  }
  try {
    return { text: new TextDecoder('gbk').decode(buf), encoding: 'GBK' }
  } catch {
    return { text: new TextDecoder().decode(buf), encoding: t('未知编码') }
  }
}

export default function LyricUpload({ track, onCancel, onUploaded }: Props) {
  const t = useT()
  const formatLabel: Record<string, string> = {
    lrc: 'LRC',
    plain: t('纯文本'),
    ttml: 'TTML',
    yrc: t('逐字歌词 (YRC)'),
    yaml: 'Lyricsfile YAML',
  }
  const { current, playing, play, seek, audioRef } = usePlayer()
  const { time, duration } = useClock()
  const [file, setFile] = useState<LoadedFile | null>(null)
  const [reading, setReading] = useState(false)
  const [uploading, setUploading] = useState(false)
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const linesRef = useRef<HTMLDivElement>(null)

  const song = useMemo<PlayerSong>(
    () => ({
      id: track.id,
      title: track.title,
      artist: track.artist,
      album: track.album,
      duration: track.duration,
      source: 'local',
      local: true,
    }),
    [track],
  )
  const isCurrent = current?.id === track.id
  const totalDuration = duration > 0 ? duration : track.duration

  const active = useMemo(() => {
    if (!file || file.lines.length === 0) return -1
    const ms = time * 1000
    let idx = -1
    for (let i = 0; i < file.lines.length; i += 1) {
      if (file.lines[i].start <= ms) {
        if (idx < 0 || file.lines[idx].start !== file.lines[i].start) idx = i
      } else break
    }
    return idx
  }, [file, time])
  const activeWords = useMemo(() => {
    if (!(isCurrent && file && active >= 0)) return null
    const line = file.lines[active]
    const real = file.words?.find((w) => w.start === line.start)
    if (real) return real
    const next = file.lines.slice(active + 1).find((l) => l.start > line.start + 50)
    return {
      start: line.start,
      words: uniformTiming(line.text, line.start, next?.start, track.duration * 1000),
    }
  }, [active, file, isCurrent, track.duration])

  useEffect(() => {
    if (active < 0) return
    const el = linesRef.current?.querySelector<HTMLElement>(`[data-line="${active}"]`)
    el?.scrollIntoView({ block: 'center' })
  }, [active])

  const loadFile = async (picked: File) => {
    setError('')
    if (picked.size > maxLrcBytes) {
      setError(t('文件太大,歌词文件应小于 4MB'))
      return
    }
    setReading(true)
    try {
      const { text, encoding } = await decodeLrc(picked)
      if (!text.trim()) {
        setError(t('这个文件是空的'))
        return
      }
      // The server owns format detection and conversion (LRC / TTML / YAML),
      // so the preview shows exactly what will be stored.
      const parsed = await api<ParseResponse>('/api/admin/lyrics/parse', {
        method: 'POST',
        body: JSON.stringify({ content: text }),
      })
      setFile({
        name: picked.name,
        size: picked.size,
        encoding,
        raw: text,
        lrc: parsed.lrc,
        words: parsed.words,
        format: parsed.format,
        synced: parsed.synced,
        lines: parsed.lines.map((line) => ({ start: line.start, text: line.value })),
      })
      // Start the track so the preview can highlight lines right away.
      void play(song)
    } catch (err) {
      setError(
        err instanceof ApiError ? err.message : err instanceof Error ? err.message : t('无法读取文件'),
      )
    } finally {
      setReading(false)
    }
  }

  const togglePlay = () => {
    void play(song)
  }

  const jumpTo = (line: LrcLine) => {
    seek(line.start / 1000)
    if (!playing) void play(song)
  }

  const confirm = async () => {
    if (!file) return
    setUploading(true)
    setError('')
    try {
      await api('/api/admin/lyrics/upload', {
        method: 'POST',
        body: JSON.stringify({ trackId: track.id, content: file.raw, note: note.trim() || undefined }),
      })
      onUploaded(t('已上传高精度歌词: {0} · {1}({2})', track.artist, track.title, file.name))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('上传失败'))
    } finally {
      setUploading(false)
    }
  }

  return (
    <Drawer
      open
      title={t('上传高精度歌词并预览')}
      size={680}
      onClose={() => {
        if (!uploading) onCancel()
      }}
      mask={false}
      zIndex={20}
      destroyOnHidden
      styles={{ body: { paddingBottom: 76 } }}
      extra={
        <Space>
          <Button onClick={onCancel} disabled={uploading}>
            {t('取消')}
          </Button>
          <Button
            type="primary"
            loading={uploading}
            disabled={!file || reading}
            onClick={() => void confirm()}
          >
            {t('确认上传高精度歌词')}
          </Button>
        </Space>
      }
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {track.artist || t('未知艺人')} · {track.title}
        {track.duration > 0 ? `(${formatClock(track.duration)})` : ''}
      </Typography.Paragraph>

      <Upload.Dragger
        accept=".lrc,.txt,.ttml,.yrc,.yaml,.yml,text/plain,application/xml,text/yaml"
        multiple={false}
        showUploadList={false}
        disabled={reading}
        beforeUpload={(picked) => {
          void loadFile(picked)
          return false
        }}
        style={{ marginBottom: 12 }}
      >
        <p className="ant-upload-drag-icon">
          <InboxOutlined />
        </p>
        <p className="ant-upload-text">{t('拖入 .lrc / .ttml / .yrc / .yaml 文件，或点击选择')}</p>
        <p className="ant-upload-hint">{reading ? t('读取中…') : t('支持 UTF-8 与 GBK 编码')}</p>
      </Upload.Dragger>

      {file ? (
        <Space wrap style={{ marginBottom: 10 }}>
          <Typography.Text>{file.name}</Typography.Text>
          <Typography.Text type="secondary">{(file.size / 1024).toFixed(1)} KB</Typography.Text>
          <Typography.Text type="secondary">{file.encoding}</Typography.Text>
          <Tag>{formatLabel[file.format] ?? file.format}</Tag>
          <Tag>{file.synced ? (file.words?.length ? t('逐字') : t('含时间轴 · 匀速')) : t('纯文本')}</Tag>
          <Typography.Text type="secondary">
            {file.lines.length > 0
              ? t('{0} 行带时间', file.lines.length)
              : t('{0} 行', file.lrc.split('\n').length)}
          </Typography.Text>
        </Space>
      ) : null}

      <Flex align="center" gap={12} style={{ margin: '10px 0' }}>
        <Button
          type="primary"
          icon={isCurrent && playing ? <PauseCircleOutlined /> : <PlayCircleOutlined />}
          onClick={togglePlay}
        >
          {isCurrent && playing ? t('暂停') : t('播放')}
        </Button>
        <Slider
          style={{ flex: 1, margin: 0 }}
          min={0}
          max={Math.max(totalDuration, 1)}
          step={0.1}
          value={Math.min(time, Math.max(totalDuration, 1))}
          onChange={(value) => seek(value)}
          tooltip={{ formatter: (value) => formatClock(Number(value)) }}
        />
        <Typography.Text type="secondary" style={{ minWidth: 88, textAlign: 'right' }}>
          {formatClock(time)} / {formatClock(totalDuration)}
        </Typography.Text>
      </Flex>

      <Input
        placeholder={t('备注（可选，记录到版本历史）')}
        value={note}
        maxLength={200}
        disabled={uploading}
        onChange={(event) => setNote(event.target.value)}
        style={{ marginBottom: 10 }}
      />

      {error ? <Alert type="error" showIcon message={error} style={{ marginBottom: 10 }} /> : null}

      {file && file.lines.length > 0 ? (
        <div className="lrc-lines" ref={linesRef}>
          <Flex vertical gap={2}>
            {file.lines.map((line, index) => (
              <Button
                key={`${line.start}-${index}`}
                data-line={index}
                type="text"
                block
                className={index === active ? 'lrc-line active' : 'lrc-line'}
                onClick={() => jumpTo(line)}
                title={t('跳到这一句')}
                style={{ justifyContent: 'flex-start', height: 'auto', padding: '4px 10px' }}
              >
                <span className="t">{formatClock(line.start / 1000)}</span>
                <span style={{ textAlign: 'left', whiteSpace: 'pre-wrap' }}>
                  {index === active && activeWords ? (
                    <SungLine words={activeWords.words} offset={0} audio={audioRef.current} />
                  ) : (
                    line.text
                  )}
                </span>
              </Button>
            ))}
          </Flex>
        </div>
      ) : null}

      {file && file.lines.length === 0 ? <pre className="lrc-plain">{file.lrc.trim()}</pre> : null}

      {file && file.lines.length === 0 ? (
        <Typography.Paragraph type="secondary" style={{ marginTop: 10 }}>
          {t('这个文件没有时间轴,将作为纯文本歌词保存(播放器里无法逐行高亮)。')}
        </Typography.Paragraph>
      ) : null}
    </Drawer>
  )
}
