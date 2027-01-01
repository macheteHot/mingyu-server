import { useEffect, useState } from 'react'
import { Alert, Button, Flex, Modal, Spin, Typography } from 'antd'
import { responsiveImageSize, withImageSize } from './imageFormat'
import { useT } from './i18n'

export type SpectrogramSong = {
  id: string
  title: string
  fileMTime?: number
}

type LoadState =
  | { status: 'loading' }
  | { status: 'ready'; url: string }
  | { status: 'error'; message: string }

export default function SpectrogramModal({
  song,
  onClose,
}: {
  song: SpectrogramSong | null
  onClose: () => void
}) {
  const t = useT()
  const [state, setState] = useState<LoadState>({ status: 'loading' })
  const [retry, setRetry] = useState(0)

  useEffect(() => {
    if (!song) return
    const controller = new AbortController()
    let objectURL = ''
    setState({ status: 'loading' })
    const version = song.fileMTime ? `?v=${song.fileMTime}` : ''
    const displayWidth = Math.min(900, Math.max(240, window.innerWidth - 48))
    const size = responsiveImageSize(displayWidth, (displayWidth * 13) / 28)
    const url = withImageSize(
      `/api/v1/songs/${encodeURIComponent(song.id)}/spectrogram${version}`,
      size.width,
      size.height,
    )
    fetch(url, {
      credentials: 'same-origin',
      signal: controller.signal,
      headers: { Accept: 'image/avif,image/webp,image/png,image/*,*/*;q=0.8' },
    })
      .then(async (res) => {
        if (!res.ok) {
          let message = `HTTP ${res.status}`
          try {
            const data = (await res.json()) as { error?: unknown }
            if (typeof data?.error === 'string' && data.error) message = data.error
          } catch {
            // keep HTTP status fallback
          }
          throw new Error(message)
        }
        return res.blob()
      })
      .then((blob) => {
        objectURL = URL.createObjectURL(blob)
        setState({ status: 'ready', url: objectURL })
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setState({
          status: 'error',
          message: err instanceof Error ? err.message : t('频谱图生成失败'),
        })
      })
    return () => {
      controller.abort()
      if (objectURL) URL.revokeObjectURL(objectURL)
    }
  }, [song?.id, song?.fileMTime, retry])

  return (
    <Modal
      open={Boolean(song)}
      title={song ? t('频谱图 · {0}', song.title) : t('频谱图')}
      footer={null}
      width={940}
      onCancel={onClose}
      destroyOnHidden
    >
      {state.status === 'loading' ? (
        <Flex
          vertical
          align="center"
          justify="center"
          gap={12}
          style={{
            width: '100%',
            aspectRatio: '1400 / 650',
            borderRadius: 8,
            border: '1px solid var(--border)',
            background: 'linear-gradient(160deg, var(--panel-2), var(--panel))',
          }}
        >
          <Spin size="large" />
          <Typography.Text>{t('正在生成频谱图…')}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('首次生成约需几秒，生成后会缓存')}
          </Typography.Text>
        </Flex>
      ) : null}
      {state.status === 'ready' ? (
        <Flex vertical gap={10}>
          <img
            src={state.url}
            alt={t('频谱图')}
            style={{
              width: '100%',
              display: 'block',
              borderRadius: 8,
              background: 'var(--panel-2)',
            }}
          />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('横轴为时间，纵轴为频率（对数），亮度表示响度。')}
          </Typography.Text>
        </Flex>
      ) : null}
      {state.status === 'error' ? (
        <Flex vertical gap={12}>
          <div
            style={{
              width: '100%',
              aspectRatio: '1400 / 650',
              borderRadius: 8,
              border: '1px solid var(--border)',
              background: 'linear-gradient(160deg, var(--panel-2), var(--panel))',
            }}
          />
          <Alert
            type="error"
            showIcon
            message={t('频谱图生成失败')}
            description={state.message}
            action={
              <Button size="small" onClick={() => setRetry((v) => v + 1)}>
                {t('重试')}
              </Button>
            }
          />
        </Flex>
      ) : null}
    </Modal>
  )
}
