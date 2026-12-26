import type { CSSProperties } from 'react'
import { App, Button, Card, Space, Typography } from 'antd'
import { CheckOutlined, CopyOutlined } from '@ant-design/icons'
import { copyText } from './clipboard'
import { useT } from './i18n'
import { palette } from './theme'

type Props = {
  codes: string[]
  title?: string
  description?: string
  onConfirm?: () => void
  confirmText?: string
  style?: CSSProperties
}

export default function RecoveryCodes({
  codes,
  title,
  description,
  onConfirm,
  confirmText,
  style,
}: Props) {
  const t = useT()
  const { message } = App.useApp()
  const text = codes.join('\n')
  const cardTitle = title ?? t('恢复码（只显示这一次）')
  const cardDescription =
    description ??
    t('请妥善保存这些恢复码。当通行密钥和验证器都不可用时，可使用任意一个恢复码登录。每个恢复码只能使用一次，关闭后将无法再次查看。')
  const confirmLabel = confirmText ?? t('我已保存')

  const copy = async () => {
    const ok = await copyText(text)
    if (ok) message.success(t('恢复码已复制到剪贴板'))
    else message.error(t('复制失败，请手动选择复制'))
  }

  return (
    <Card
      title={cardTitle}
      style={{ borderColor: palette.accent, ...style }}
      styles={{ body: { paddingTop: 16 } }}
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {cardDescription}
      </Typography.Paragraph>
      <pre
        className="code-block"
        style={{ margin: 0, whiteSpace: 'pre-wrap', lineHeight: 1.7 }}
      >
        {text}
      </pre>
      <Space style={{ marginTop: 14 }} wrap>
        <Button type="primary" icon={<CopyOutlined />} onClick={() => void copy()}>
          {t('复制全部')}
        </Button>
        {onConfirm ? (
          <Button icon={<CheckOutlined />} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        ) : null}
      </Space>
    </Card>
  )
}
