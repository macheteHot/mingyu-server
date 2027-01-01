import { useState } from 'react'
import { Button, Dropdown, Space } from 'antd'
import { DownOutlined, SortAscendingOutlined, SortDescendingOutlined } from '@ant-design/icons'
import { useT } from './i18n'

const fields = {
  artists: { name: '名称', created: '入库时间', albumCount: '专辑数', songCount: '歌曲数' },
  albums: { name: '名称', created: '入库时间', artist: '歌手', year: '年份', songCount: '歌曲数', duration: '时长' },
  songs: {
    title: '标题', created: '入库时间', artist: '歌手', album: '专辑', year: '年份',
    duration: '时长', format: '格式', bitRate: '码率', size: '文件大小',
  },
}

export function useAdminLibrarySort(kind: keyof typeof fields, setPage: (page: number) => void) {
  const t = useT()
  const options: Record<string, string> = fields[kind]
  const [sort, setSort] = useState(kind === 'songs' ? 'title' : 'name')
  const [order, setOrder] = useState<'asc' | 'desc'>('asc')
  const ascending = order === 'asc'
  const control = (
    <Space.Compact>
      <Dropdown
        trigger={['click']}
        menu={{
          selectable: true,
          selectedKeys: [sort],
          items: Object.entries(options).map(([key, label]) => ({ key, label: t(label) })),
          onClick: ({ key }) => {
            if (key === sort) return
            setSort(key)
            setOrder(['name', 'title', 'album', 'artist', 'format'].includes(key) ? 'asc' : 'desc')
            setPage(1)
          },
        }}
      >
        <Button>{t('排序')} · {t(options[sort])} <DownOutlined /></Button>
      </Dropdown>
      <Button
        title={t(ascending ? '切换为降序' : '切换为升序')}
        aria-label={t(ascending ? '切换为降序' : '切换为升序')}
        icon={ascending ? <SortAscendingOutlined /> : <SortDescendingOutlined />}
        onClick={() => {
          setOrder(ascending ? 'desc' : 'asc')
          setPage(1)
        }}
      />
    </Space.Compact>
  )
  return { sort, order, control }
}

export function AddedTime({ value, compact = false }: { value: string; compact?: boolean }) {
  const t = useT()
  const date = new Date(value)
  if (!value || Number.isNaN(date.getTime())) return <>—</>
  return (
    <time dateTime={value} title={`${t('入库时间')} · ${date.toLocaleString()}`}>
      {compact ? `${t('入库')} · ${date.toLocaleDateString()}` : date.toLocaleString()}
    </time>
  )
}
