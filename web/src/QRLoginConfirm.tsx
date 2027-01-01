import { useEffect, useState } from 'react'
import { Alert, Button, Card, Flex, Spin, Typography } from 'antd'
import { CheckCircleOutlined } from '@ant-design/icons'
import { ApiError, api } from './api'
import { authErrorMessage } from './auth'
import { useT } from './i18n'
import { navigate } from './router'
import type { Me } from './types'

type QRStatus = {
  status: string
  expiresAt: string
}

type Phase = 'loading' | 'ready' | 'confirming' | 'done' | 'expired' | 'error'

export default function QRLoginConfirm({ me }: { me: Me }) {
  const t = useT()
  const [ticket] = useState(() => {
    const raw = new URLSearchParams(window.location.search).get('ticket') ?? ''
    return raw.trim()
  })
  const [phase, setPhase] = useState<Phase>('loading')
  const [error, setError] = useState('')

  useEffect(() => {
    if (!ticket) {
      setPhase('error')
      setError(t('二维码链接无效，请重新扫码。'))
      return
    }
    let cancelled = false
    api<QRStatus>('/api/v1/auth/qr/scan', {
      method: 'POST',
      body: JSON.stringify({ ticket }),
    })
      .then((res) => {
        if (cancelled) return
        if (res.status === 'confirmed') {
          setPhase('done')
          return
        }
        if (res.status === 'consumed') {
          setPhase('expired')
          setError(t('二维码已被使用，请在电脑上刷新后重新扫码。'))
          return
        }
        if (res.status === 'expired') {
          setPhase('expired')
          setError(t('二维码已过期，请在电脑上刷新后重新扫码。'))
          return
        }
        setPhase('ready')
      })
      .catch((err) => {
        if (cancelled) return
        setPhase('expired')
        setError(authErrorMessage(err, t('二维码无效或已过期，请在电脑上刷新后重新扫码。')))
      })
    return () => {
      cancelled = true
    }
  }, [ticket, t])

  const confirm = async () => {
    setPhase('confirming')
    setError('')
    try {
      const res = await api<QRStatus>('/api/v1/auth/qr/confirm', {
        method: 'POST',
        body: JSON.stringify({ ticket }),
      })
      if (res.status === 'confirmed') {
        setPhase('done')
        return
      }
      setPhase('error')
      setError(t('扫码登录状态异常，请重新扫码。'))
    } catch (err) {
      if (err instanceof ApiError && (err.status === 404 || err.status === 409)) {
        setPhase('expired')
        setError(authErrorMessage(err, t('二维码已过期或已被使用，请在电脑上刷新后重新扫码。')))
        return
      }
      setPhase('error')
      setError(authErrorMessage(err, t('确认扫码登录失败，请重试')))
    }
  }

  const goHome = () => navigate('/overview')

  return (
    <div className="center-page">
      <Card style={{ width: 400 }}>
        <Typography.Title level={4} style={{ marginTop: 0, marginBottom: 12 }}>
          {t('扫码登录')}
        </Typography.Title>
        {phase === 'loading' ? (
          <Flex vertical align="center" gap={12} style={{ padding: '24px 0' }}>
            <Spin />
            <Typography.Text type="secondary">{t('正在验证二维码…')}</Typography.Text>
          </Flex>
        ) : null}
        {phase === 'ready' || phase === 'confirming' ? (
          <Flex vertical gap={14}>
            <Typography.Paragraph style={{ marginBottom: 0 }}>
              {t('确认在电脑上登录你的账号？')}
            </Typography.Paragraph>
            <Typography.Text type="secondary">
              {t('当前账号：')}
              {me.username}
            </Typography.Text>
            <Flex gap={8}>
              <Button
                type="primary"
                size="large"
                block
                loading={phase === 'confirming'}
                onClick={() => void confirm()}
              >
                {t('确认登录')}
              </Button>
              <Button size="large" onClick={goHome}>
                {t('取消')}
              </Button>
            </Flex>
          </Flex>
        ) : null}
        {phase === 'done' ? (
          <Flex vertical align="center" gap={14} style={{ padding: '12px 0' }}>
            <CheckCircleOutlined style={{ fontSize: 48, color: '#52d6c7' }} />
            <Typography.Text strong>{t('已确认登录，请在电脑上继续。')}</Typography.Text>
            <Button type="primary" size="large" block onClick={goHome}>
              {t('进入 Mingyu')}
            </Button>
          </Flex>
        ) : null}
        {phase === 'expired' || phase === 'error' ? (
          <Flex vertical gap={12}>
            <Alert
              type={phase === 'expired' ? 'warning' : 'error'}
              showIcon
              message={error || t('二维码无效或已过期')}
            />
            <Button size="large" block onClick={goHome}>
              {t('进入 Mingyu')}
            </Button>
          </Flex>
        ) : null}
      </Card>
    </div>
  )
}
