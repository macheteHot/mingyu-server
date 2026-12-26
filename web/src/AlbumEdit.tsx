import { useState } from 'react'
import { App, Button, Flex, Input, InputNumber, Modal } from 'antd'
import { EditOutlined } from '@ant-design/icons'
import { api } from './api'
import { AdminCover } from './AdminCover'
import { useT } from './i18n'

export function AlbumEdit({
  album,
  refresh,
  size,
  iconOnly,
}: {
  album: { id: string; name: string; artist: string; year: number; cover: string }
  refresh: () => void
  size?: 'small' | 'middle' | 'large'
  iconOnly?: boolean
}) {
  const t = useT()
  const { message, modal } = App.useApp()
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const [artist, setArtist] = useState('')
  const [year, setYear] = useState<number | null>(null)
  const [saving, setSaving] = useState(false)

  const openModal = () => {
    setName(album.name || '')
    setArtist(album.artist || '')
    setYear(album.year || null)
    setOpen(true)
  }

  const save = async () => {
    if (saving) return
    const nextName = name.trim()
    const nextArtist = artist.trim()
    if (!nextName || !nextArtist) {
      message.error(t('专辑名和专辑艺人不能为空'))
      return
    }
    const nextYear = Number(year) || 0
    const infoChanged =
      nextName !== album.name || nextArtist !== album.artist || nextYear !== album.year
    if (!infoChanged) {
      setOpen(false)
      return
    }
    setSaving(true)
    try {
      await api(`/api/admin/library/album?id=${encodeURIComponent(album.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ name: nextName, artist: nextArtist, year: nextYear }),
      })
      message.success(t('已保存'))
      setOpen(false)
      refresh()
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const removeCover = () => {
    modal.confirm({
      title: t('移除封面'),
      content: t('移除「{0}」的封面?重新扫描后会生成新的占位图。', album.name),
      okText: t('移除'),
      cancelText: t('取消'),
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await api(`/api/admin/library/album/cover?id=${encodeURIComponent(album.id)}`, {
            method: 'DELETE',
          })
          message.success(t('封面已移除'))
          refresh()
        } catch (err) {
          message.error(err instanceof Error ? err.message : t('移除封面失败'))
        }
      },
    })
  }

  return (
    <>
      <Button
        size={size}
        type={iconOnly ? 'text' : 'default'}
        icon={iconOnly ? <EditOutlined /> : undefined}
        aria-label={t('编辑资料')}
        title={t('编辑资料')}
        style={iconOnly ? { width: 22, height: 22, minWidth: 22, padding: 0 } : undefined}
        onClick={openModal}
      >
        {iconOnly ? null : t('编辑资料')}
      </Button>
      <Modal
        title={t('专辑资料')}
        open={open}
        onOk={() => void save()}
        onCancel={() => {
          if (!saving) setOpen(false)
        }}
        confirmLoading={saving}
        okText={t('保存')}
        cancelText={t('取消')}
        cancelButtonProps={{ disabled: saving }}
        destroyOnHidden
      >
        <Flex vertical gap={12}>
          <Flex align="center" gap={14}>
            <div style={{ width: 84, height: 84, flex: 'none' }}>
              <AdminCover id={album.cover} label={album.name} version={0} />
            </div>
            <Button size="small" danger disabled={saving} onClick={removeCover}>
              {t('移除封面')}
            </Button>
          </Flex>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('专辑名')}
            maxLength={200}
          />
          <Input
            value={artist}
            onChange={(e) => setArtist(e.target.value)}
            placeholder={t('专辑艺人')}
            maxLength={200}
          />
          <InputNumber
            min={0}
            max={9999}
            precision={0}
            value={year}
            onChange={(value) => setYear(value == null ? null : Number(value))}
            placeholder={t('年份')}
            style={{ width: '100%' }}
          />
        </Flex>
      </Modal>
    </>
  )
}
