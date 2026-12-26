import { useState } from 'react'
import { Alert, Button, Card, Flex, Space, Tabs, Tag, Typography, Upload } from 'antd'
import { DeleteOutlined, UploadOutlined } from '@ant-design/icons'
import { api } from './api'
import { useT } from './i18n'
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
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [tab, setTab] = useState<'security' | 'tokens'>(me.builtin ? 'security' : 'tokens')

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

  const login = me.demoMode ? t('演示模式') : me.devMode ? t('开发模式') : t('内置账号')
  const role = me.isAdmin ? t('管理员') : t('普通用户')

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
            </Space>

            {error ? <Alert type="error" showIcon message={error} style={{ marginTop: 12 }} /> : null}
          </div>
        </Flex>

      </Card>

      <Card
        size="small"
        style={{ marginBottom: 16, borderColor: palette.border }}
        styles={{ body: { padding: '0 16px' } }}
      >
        <Tabs
          activeKey={tab}
          onChange={(key) => setTab(key as 'security' | 'tokens')}
          tabBarStyle={{ marginBottom: 0 }}
          items={[
            ...(me.builtin ? [{ key: 'security', label: t('账号安全') }] : []),
            { key: 'tokens', label: t('客户端令牌') },
          ]}
        />
      </Card>

      {tab === 'security' && me.builtin ? <Security onUpdated={onUpdated} /> : null}
      {tab === 'tokens' ? <Tokens me={me} /> : null}
    </>
  )
}
