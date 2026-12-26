import { useState, useEffect } from 'react'
import { App, Button, Flex, Input, Modal, Popconfirm, Typography } from 'antd'
import { DeleteOutlined } from '@ant-design/icons'
import { api } from './api'
import { useMusic } from './Music'
import { navigate } from './router'
import { playlistError } from './v1-playlists'
import { useT } from './i18n'

const path = '/api/v1/smart-playlists'
type Rule = { id: string; name: string; rules: string }
type RuleList = { items: Rule[]; total: number }
export function SaveFilter({ scope }: { scope: string }) {
  const t = useT()
  const [name, setName] = useState(''),
    [open, show] = useState(false),
    [busy, setBusy] = useState(false)
  const { message } = App.useApp(),
    music = useMusic()
  async function save() {
    const params = new URLSearchParams(window.location.search),
      rules = new URLSearchParams()
    for (const key of [
      'artist',
      'album',
      ...['Q', 'Sort', 'Format', 'Quality', 'Source'].map((field) => scope + field),
    ]) {
      const v = params.get(key)
      if (v) rules.set(key, v)
    }
    setBusy(true)
    try {
      await api(path, { method: 'POST', body: JSON.stringify({ name, rules: rules.toString() }) })
      music.changed()
      message.success(t('已保存到「我的歌单」'))
      show(false)
    } catch (e) {
      message.error(playlistError(e, t('保存智能歌单失败')))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <Button
        onClick={() => {
          setName('')
          show(true)
        }}
      >
        {t('保存为智能歌单')}
      </Button>
      <Modal
        title={t('新建智能歌单')}
        open={open}
        onCancel={() => show(false)}
        onOk={save}
        confirmLoading={busy}
        okText={t('保存')}
        cancelText={t('取消')}
        okButtonProps={{ disabled: !name.trim() }}
      >
        <p>
          {t(
            '保存当前歌手、专辑、搜索、筛选和排序条件。每次打开时自动匹配最新曲库。仅在 Web 中显示，可将匹配结果添加到普通歌单以同步到客户端。',
          )}
        </p>
        <Input
          placeholder={t('智能歌单名称')}
          maxLength={100}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Modal>
    </>
  )
}
export function SmartPlaylists() {
  const t = useT()
  const [lists, setLists] = useState<Rule[]>([])
  const { message } = App.useApp(),
    music = useMusic()
  useEffect(() => {
    const c = new AbortController()
    api<RuleList>(path, { signal: c.signal })
      .then((res) => setLists(res.items ?? []))
      .catch((e) => {
        if (!c.signal.aborted) message.error(playlistError(e, t('无法读取智能歌单')))
      })
    return () => c.abort()
  }, [music.version, message])
  if (!lists.length)
    return (
      <Button type="link" onClick={() => navigate('/library?tab=songs&filters=1')}>
        {t('用曲库筛选创建智能歌单')}
      </Button>
    )
  return (
    <>
      <Typography.Text type="secondary">{t('智能歌单 · {0}', lists.length)}</Typography.Text>
      {lists.map((p) => (
        <Flex key={p.id} align="center">
          <Button
            style={{ flex: 1, minWidth: 0, justifyContent: 'start' }}
            type="text"
            onClick={() => navigate('/library?filters=1&' + p.rules)}
          >
            <span className="ellipsis">{p.name}</span>
          </Button>
          <Popconfirm
            title={t('删除智能歌单？曲库不受影响。')}
            onConfirm={async () => {
              try {
                await api(path + '/' + encodeURIComponent(p.id), { method: 'DELETE' })
                setLists((old) => old.filter((l) => l.id !== p.id))
              } catch (e) {
                message.error(playlistError(e, t('删除智能歌单失败')))
              }
            }}
          >
            <Button
              type="text"
              aria-label={t('删除智能歌单')}
              icon={<DeleteOutlined />}
            />
          </Popconfirm>
        </Flex>
      ))}
      <Typography.Text type="secondary">{t('普通歌单')}</Typography.Text>
    </>
  )
}
