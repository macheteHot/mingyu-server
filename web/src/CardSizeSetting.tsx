import { Button, Flex, Popover, Slider, Typography } from 'antd'
import { SettingOutlined } from '@ant-design/icons'
import { useT } from './i18n'
import {
  CARD_SIZE_MAX,
  CARD_SIZE_MIN,
  PAGE_SIZE_MAX,
  PAGE_SIZE_MIN,
  PAGE_SIZE_STEP,
} from './useCardSize'

export function CardSizeSetting({
  value,
  onChange,
  pageSize,
  onPageSizeChange,
}: {
  value: number
  onChange: (value: number) => void
  pageSize: number
  onPageSizeChange: (value: number) => void
}) {
  const t = useT()
  return (
    <Popover
      trigger="click"
      placement="bottomRight"
      content={
        <div style={{ width: 220 }}>
          <Flex justify="space-between" align="center" style={{ marginBottom: 4 }}>
            <Typography.Text strong>{t('卡片大小')}</Typography.Text>
            <Typography.Text type="secondary">{value}px</Typography.Text>
          </Flex>
          <Slider
            min={CARD_SIZE_MIN}
            max={CARD_SIZE_MAX}
            step={10}
            value={value}
            onChange={onChange}
          />
          <Flex justify="space-between" align="center" style={{ marginTop: 14, marginBottom: 4 }}>
            <Typography.Text strong>{t('每页数量')}</Typography.Text>
            <Typography.Text type="secondary">{pageSize}</Typography.Text>
          </Flex>
          <Slider
            min={PAGE_SIZE_MIN}
            max={PAGE_SIZE_MAX}
            step={PAGE_SIZE_STEP}
            value={pageSize}
            onChange={onPageSizeChange}
          />
        </div>
      }
    >
      <Button icon={<SettingOutlined />}>{t('设置')}</Button>
    </Popover>
  )
}
