import { useCallback, useEffect, useRef, useState } from 'react'
import { Alert, Button, Flex, QRCode, Spin, Typography } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { api } from './api'
import { authErrorMessage } from './auth'
import { useT } from './i18n'

type QRStart = {
  id: string
  secret: string
  qrUrl: string
  expiresAt: string
}

type QRStatus = {
  status: string
  expiresAt: string
}

type Phase = 'loading' | 'pending' | 'scanned' | 'confirmed' | 'expired' | 'error'

export default function QRLoginPanel({ onDone }: { onDone: () => Promise<void> }) {
  const t = useT()
  const [session, setSession] = useState<QRStart | null>(null)
  const [phase, setPhase] = useState<Phase>('loading')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [now, setNow] = useState(() => Date.now())
  const sourceRef = useRef<EventSource | null>(null)
  const claimingRef = useRef(false)
  const loadSeqRef = useRef(0)

  const claim = useCallback(
    async (current: QRStart) => {
      if (claimingRef.current) return
      claimingRef.current = true
      setPhase('confirmed')
      setError('')
      try {
        await api('/api/v1/auth/qr/claim', {
          method: 'POST',
          body: JSON.stringify({ id: current.id, secret: current.secret }),
        })
        await onDone()
      } catch (err) {
        claimingRef.current = false
        setError(authErrorMessage(err, t('扫码登录失败，请刷新二维码重试')))
        setPhase('error')
      }
    },
    [onDone, t],
  )

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current
    sourceRef.current?.close()
    sourceRef.current = null
    claimingRef.current = false
    setLoading(true)
    setError('')
    setPhase('loading')
    setSession(null)
    try {
      const res = await api<QRStart>('/api/v1/auth/qr/start', { method: 'POST' })
      if (seq !== loadSeqRef.current) return
      setSession(res)
      setNow(Date.now())
      setPhase('pending')
    } catch (err) {
      if (seq !== loadSeqRef.current) return
      setError(authErrorMessage(err, t('生成扫码登录二维码失败')))
      setPhase('error')
    } finally {
      if (seq === loadSeqRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    void load()
    return () => {
      loadSeqRef.current += 1
      sourceRef.current?.close()
      sourceRef.current = null
    }
  }, [load])

  useEffect(() => {
    if (!session) return
    sourceRef.current?.close()
    const url =
      '/api/v1/auth/qr/' +
      encodeURIComponent(session.id) +
      '/events?secret=' +
      encodeURIComponent(session.secret)
    const source = new EventSource(url)
    sourceRef.current = source
    source.onmessage = (event) => {
      let data: QRStatus
      try {
        data = JSON.parse(event.data) as QRStatus
      } catch {
        return
      }
      if (data.status === 'confirmed') {
        source.close()
        if (sourceRef.current === source) sourceRef.current = null
        void claim(session)
      } else if (data.status === 'expired' || data.status === 'consumed') {
        source.close()
        if (sourceRef.current === source) sourceRef.current = null
        setPhase('expired')
      } else if (data.status === 'scanned' || data.status === 'pending') {
        setPhase(data.status)
      }
    }
    return () => {
      source.close()
      if (sourceRef.current === source) sourceRef.current = null
    }
  }, [session, claim])

  useEffect(() => {
    if (!session) return
    const expiresAt = Date.parse(session.expiresAt)
    const timer = window.setInterval(() => {
      const current = Date.now()
      setNow(current)
      if (Number.isFinite(expiresAt) && current >= expiresAt) {
        sourceRef.current?.close()
        sourceRef.current = null
        setPhase((prev) => (prev === 'pending' || prev === 'scanned' || prev === 'loading' ? 'expired' : prev))
      }
    }, 1000)
    return () => window.clearInterval(timer)
  }, [session])

  if (!session) {
    return (
      <Flex vertical align="center" gap={12} style={{ padding: '24px 0' }}>
        {loading ? <Spin /> : null}
        <Typography.Text type="secondary">
          {loading ? t('正在生成二维码…') : t('生成扫码登录二维码失败')}
        </Typography.Text>
        {error ? <Alert type="error" showIcon message={error} style={{ width: '100%' }} /> : null}
        {!loading ? (
          <Button icon={<ReloadOutlined />} onClick={() => void load()}>
            {t('重新生成')}
          </Button>
        ) : null}
      </Flex>
    )
  }

  const expiresAt = Date.parse(session.expiresAt)
  const remaining = Number.isFinite(expiresAt) ? Math.max(0, Math.ceil((expiresAt - now) / 1000)) : 0
  const expired = phase === 'expired' || remaining <= 0
  const statusText =
    phase === 'scanned'
      ? t('已扫码，请在手机上确认登录')
      : phase === 'confirmed'
        ? t('已确认，正在登录…')
        : t('请使用手机扫描二维码并确认登录')

  return (
    <Flex vertical align="center" gap={10}>
      <div
        className="qr-image"
        style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', flex: 'none' }}
      >
        {expired ? (
          <Flex align="center" justify="center" style={{ width: 160, height: 160 }}>
            <Typography.Text type="secondary" style={{ textAlign: 'center', padding: 12 }}>
              {t('二维码已过期\n请刷新')}
            </Typography.Text>
          </Flex>
        ) : (
          <div style={{ position: 'relative', width: 160, height: 160 }}>
            <QRCode
              value={session.qrUrl}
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
      {!expired ? (
        <Typography.Text style={{ textAlign: 'center' }}>{statusText}</Typography.Text>
      ) : null}
      <Typography.Text type="secondary" style={{ textAlign: 'center' }}>
        {expired
          ? t('二维码已过期，请刷新后重新扫码')
          : t('二维码 {0} 秒内有效，仅可使用一次', remaining)}
      </Typography.Text>
      {error ? <Alert type="error" showIcon message={error} style={{ width: '100%' }} /> : null}
      <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load()}>
        {t('刷新二维码')}
      </Button>
    </Flex>
  )
}
