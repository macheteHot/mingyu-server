import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Flex, Modal, QRCode, Typography } from 'antd'
import { MobileOutlined, ReloadOutlined } from '@ant-design/icons'
import { api } from './api'
import { useT } from './i18n'

type AppHandoff = { code: string; serverUrl: string; expiresAt: string }

export function useIsMobile() {
  const [mobile, setMobile] = useState(() => window.matchMedia('(max-width: 760px)').matches)
  useEffect(() => {
    const media = window.matchMedia('(max-width: 760px)')
    const onChange = () => setMobile(media.matches)
    media.addEventListener('change', onChange)
    return () => media.removeEventListener('change', onChange)
  }, [])
  return mobile
}

export default function AppHandoffCard({ mobile }: { mobile: boolean }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [handoff, setHandoff] = useState<AppHandoff | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [now, setNow] = useState(() => Date.now())

  const load = useCallback(async (): Promise<AppHandoff | null> => {
    setLoading(true)
    setError('')
    try {
      const res = await api<AppHandoff>('/api/v1/auth/app-handoff', {
        method: 'POST',
      })
      setHandoff(res)
      setNow(Date.now())
      return res
    } catch (err) {
      setHandoff(null)
      setError(err instanceof Error ? err.message : t('生成登录二维码失败'))
      return null
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (mobile && !handoff && !loading && !error) void load()
    // `loading` and `error` are intentionally omitted to avoid retry loops.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mobile, handoff])

  useEffect(() => {
    if (open && !loading && (!handoff || Date.parse(handoff.expiresAt) <= Date.now())) void load()
    // `loading` is intentionally omitted so a failed attempt does not loop.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, handoff])

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])

  const expiresAt = handoff ? Date.parse(handoff.expiresAt) : 0
  const remaining = expiresAt ? Math.max(0, Math.ceil((expiresAt - now) / 1000)) : 0
  const expired = !handoff || remaining <= 0
  const link = handoff
    ? `mingyu://login?server=${encodeURIComponent(handoff.serverUrl)}&code=${encodeURIComponent(handoff.code)}`
    : ''

  const openMobileApp = async () => {
    if (loading) return
    const res = handoff && !expired ? handoff : await load()
    if (!res) return
    window.location.href = `mingyu://login?server=${encodeURIComponent(res.serverUrl)}&code=${encodeURIComponent(res.code)}`
  }

  if (mobile) {
    return (
      <Flex vertical gap={8} style={{ marginBottom: 16 }}>
        {!expired && link ? (
          <Button type="primary" size="large" block icon={<MobileOutlined />} href={link}>
            {t('登录到 App')}
          </Button>
        ) : (
          <Button
            type="primary"
            size="large"
            block
            icon={<MobileOutlined />}
            loading={loading}
            onClick={() => void openMobileApp()}
          >
            {t('登录到 App')}
          </Button>
        )}
        {error ? <Alert type="error" showIcon message={error} /> : null}
      </Flex>
    )
  }

  return (
    <>
      <Button
        block
        shape="round"
        type="primary"
        icon={<MobileOutlined />}
        style={{ fontWeight: 600 }}
        onClick={() => setOpen(true)}
      >
        {t('登录到 App')}
      </Button>
      <Modal
        open={open}
        onCancel={() => setOpen(false)}
        footer={null}
        title={t('登录到 App')}
        width={520}
        destroyOnHidden
      >
        <Flex align="center" gap={20} wrap style={{ paddingTop: 8 }}>
          <div
            className="qr-image"
            style={{
              flex: 'none',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            {expired ? (
              <Typography.Text type="secondary" style={{ textAlign: 'center', padding: 12 }}>
                {loading ? t('生成中…') : t('二维码已过期\n请刷新')}
              </Typography.Text>
            ) : (
              <div style={{ position: 'relative', width: 160, height: 160 }}>
                <QRCode
                  value={link}
                  size={160}
                  errorLevel="H"
                  bordered={false}
                  color="#000000"
                  bgColor="#ffffff"
                />
                <img
                  src="/qr-logo.svg"
                  alt=""
                  style={{
                    position: 'absolute',
                    top: '50%',
                    left: '50%',
                    width: 40,
                    height: 40,
                    transform: 'translate(-50%, -50%)',
                    pointerEvents: 'none',
                  }}
                />
              </div>
            )}
          </div>
          <Flex vertical gap={8} style={{ flex: 1, minWidth: 220 }}>
            <Typography.Text>
              {t('请使用 iPhone 相机扫描二维码，在鸣玉 App 中登录。')}
            </Typography.Text>
            <Typography.Text type="secondary">
              {loading
                ? t('正在生成登录二维码…')
                : expired
                  ? t('二维码已过期，请刷新后重新扫码')
                  : t('二维码 {0} 秒内有效，仅可使用一次', remaining)}
            </Typography.Text>
            <Flex gap={8} wrap>
              {expired ? (
                <Button type="primary" icon={<MobileOutlined />} disabled>
                  {t('打开 App')}
                </Button>
              ) : (
                <Button type="primary" icon={<MobileOutlined />} href={link}>
                  {t('打开 App')}
                </Button>
              )}
              <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load()}>
                {t('刷新二维码')}
              </Button>
            </Flex>
            {error ? <Alert type="error" showIcon message={error} /> : null}
          </Flex>
        </Flex>
      </Modal>
    </>
  )
}
