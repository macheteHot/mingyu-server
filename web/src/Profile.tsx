import { useState } from 'react'
import { Alert, Button, Card, Flex, Segmented, Space, Tag, Typography, Upload } from 'antd'
import {
  DeleteOutlined,
  IdcardOutlined,
  LogoutOutlined,
  SafetyCertificateOutlined,
  TranslationOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import { api } from './api'
import { useLang, useT, type Lang } from './i18n'
import { logout } from './logout'
import Avatar from './Avatar'
import { squareJpeg } from './image'
import { palette } from './theme'
import Tokens from './Tokens'
import Security from './Security'
import type { Me } from './types'

type Props = {
  me: Me
  onUpdated: () => Promise<void> | void
}

export default function Profile({ me, onUpdated }: Props) {
  const t = useT()
  const { lang, changeLang } = useLang()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const upload = async (file: File) => {
    setBusy(true)
    setError('')
    try {
      const blob = await squareJpeg(file)
      const form = new FormData()
      form.append('avatar', blob, 'avatar.jpg')
      await api('/api/v1/me/avatar', { method: 'POST', body: form })
      await onUpdated()
    } catch (err) {
      setError(err instanceof Error ? err.message : t('上传失败'))
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    setBusy(true)
    setError('')
    try {
      await api('/api/v1/me/avatar', { method: 'DELETE' })
      await onUpdated()
    } catch (err) {
      setError(err instanceof Error ? err.message : t('移除失败'))
    } finally {
      setBusy(false)
    }
  }

  const logoutAccount = async () => {
    setBusy(true)
    setError('')
    try {
      await logout()
      await onUpdated()
    } catch (err) {
      setError(err instanceof Error ? err.message : t('退出登录失败'))
      setBusy(false)
    }
  }

  const login = me.demoMode ? t('演示模式') : me.devMode ? t('开发模式') : t('内置账号')
  const role = me.isAdmin ? t('管理员') : t('普通用户')
  const meta = [
    { label: t('账号来源'), value: login, icon: <IdcardOutlined /> },
    { label: t('账号角色'), value: role, icon: <SafetyCertificateOutlined /> },
    { label: t('头像状态'), value: me.hasAvatar ? t('已设置') : t('未设置'), icon: <IdcardOutlined /> },
  ]

  return (
    <>
      <Card
        style={{
          marginBottom: 16,
          overflow: 'hidden',
          borderColor: palette.border,
          background: `radial-gradient(circle at 0% 0%, ${palette.accentSoft}, transparent 44%), ${palette.panel}`,
        }}
        styles={{ body: { padding: 24 } }}
      >
        <Flex align="center" gap={24} wrap>
          <Avatar me={me} size={104} />
          <div style={{ flex: 1, minWidth: 260 }}>
            <Flex align="center" gap={10} wrap>
              <Typography.Title level={3} style={{ margin: 0 }}>
                {me.username}
              </Typography.Title>
              <Tag color={me.isAdmin ? 'gold' : undefined}>{role}</Tag>
              <Tag>{login}</Tag>
            </Flex>
            <Typography.Paragraph type="secondary" style={{ margin: '8px 0 0' }}>
              {me.isAdmin
                ? t('管理曲库、音源、刮削、用户与系统设置，同时管理个人账号。')
                : t('管理个人头像、账号安全与音乐客户端令牌。')}
            </Typography.Paragraph>

            <Space wrap style={{ marginTop: 16 }}>
              <Upload
                accept="image/jpeg,image/png,image/webp"
                showUploadList={false}
                disabled={busy}
                beforeUpload={(file) => {
                  void upload(file)
                  return false
                }}
              >
                <Button icon={<UploadOutlined />} loading={busy}>
                  {me.hasAvatar ? t('更换头像') : t('上传头像')}
                </Button>
              </Upload>
              {me.hasAvatar ? (
                <Button
                  icon={<DeleteOutlined />}
                  danger
                  disabled={busy}
                  onClick={() => void remove()}
                >
                  {t('移除头像')}
                </Button>
              ) : null}
              <Button
                icon={<LogoutOutlined />}
                danger
                disabled={busy}
                onClick={() => void logoutAccount()}
              >
                {t('退出登录')}
              </Button>
            </Space>

            {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
          </div>
        </Flex>

        <Flex gap={12} wrap style={{ marginTop: 20 }}>
          {meta.map((item) => (
            <Flex
              key={item.label}
              align="center"
              gap={10}
              style={{
                flex: '1 1 180px',
                minWidth: 0,
                padding: '10px 14px',
                border: `1px solid ${palette.border}`,
                borderRadius: 12,
                background: palette.panel2,
              }}
            >
              <Typography.Text type="secondary" style={{ fontSize: 16 }}>
                {item.icon}
              </Typography.Text>
              <Flex vertical style={{ minWidth: 0, lineHeight: 1.35 }}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {item.label}
                </Typography.Text>
                <Typography.Text strong ellipsis>
                  {item.value}
                </Typography.Text>
              </Flex>
            </Flex>
          ))}
        </Flex>
      </Card>

      <Card size="small" style={{ marginBottom: 16, borderColor: palette.border }}>
        <Flex align="center" justify="space-between" gap={12} wrap>
          <Flex align="center" gap={10}>
            <Typography.Text type="secondary" style={{ fontSize: 18 }}>
              <TranslationOutlined />
            </Typography.Text>
            <div>
              <Typography.Text strong>{t('界面语言')}</Typography.Text>
              <div>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('默认跟随系统语言')}
                </Typography.Text>
              </div>
            </div>
          </Flex>
          <Segmented
            value={lang}
            onChange={(value) => changeLang(value as Lang)}
            options={[
              { label: '中文', value: 'zh' },
              { label: 'English', value: 'en' },
            ]}
          />
        </Flex>
      </Card>

      {me.builtin ? <Security onUpdated={onUpdated} /> : null}
      <Tokens me={me} />
    </>
  )
}
