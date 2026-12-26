import { useState } from 'react'
import { App, Button, Card, Collapse, Empty, Flex, Input, Typography } from 'antd'
import { CopyOutlined, DownloadOutlined, SearchOutlined } from '@ant-design/icons'
import { copyText } from './clipboard'
import type { Section } from './Layout'
import type { Me } from './types'
import { installApp, useInstallState } from './pwa'
import { useT } from './i18n'
import './help.css'

type Guide = {
  title: string
  intro: string
  rows: [string, string][]
  link?: [Section, string]
  copy?: boolean
}

export default function Help({
  me,
  onNavigate,
}: {
  me: Me
  onNavigate: (section: Section) => void
}) {
  const t = useT()
  const { message } = App.useApp()
  const install = useInstallState()
  const [query, setQuery] = useState('')
  const guides: Guide[] = [
    me.demoMode
      ? {
          title: t('搜索音乐'),
          intro: t('在搜索框中输入歌名、艺人或专辑，搜索本地曲库。'),
          link: ['search', t('打开搜索')],
          rows: [
            [t('歌名 / 艺人 / 专辑'), t('输入关键词即可搜索本地曲库。')],
            [t('歌曲 ID'), t('粘贴曲库中的 so-… 歌曲 ID 可直接定位。')],
          ],
        }
      : {
          title: t('搜索音乐'),
          intro: t('在搜索框中输入歌名、艺人或专辑。'),
          link: ['search', t('打开搜索')],
          rows: [
            [t('夜曲'), t('先搜本地曲库。没有匹配时，查询个人默认音源或第一个已启用的音源。')],
            [t('音源范围'), t('在搜索框上方选择自动、已启用的插件音源或全部音源。')],
            [
              t('链接或 ID'),
              t('直接粘贴音源支持的链接、ID 或曲库中的 so-… 歌曲 ID。'),
            ],
          ],
        },
    {
      title: t('播放与队列'),
      intro: t('从首页点「随心听」，或在曲库里找到专辑和歌手。切换页面时播放会继续。'),
      link: ['library', t('浏览曲库')],
      rows: [
        [
          t('批量播放'),
          t('勾选曲目后点「播放所选」或「随机播放」。曲库支持跨页选择，歌词和刮削页只播放本页。'),
        ],
        [t('下一首播放'), t('点歌曲旁的「…」插到当前歌曲后面。选「加入队列」则追加到末尾。')],
        [
          t('收藏和歌单'),
          t('点爱心收藏歌曲，点「…」添加到已有或新建歌单。歌单按加入时间倒序显示，支持搜索和批量移除。'),
        ],
        [
          t('沉浸播放'),
          t('点击底栏歌曲信息或上滑打开播放器。点歌词右侧的信息按钮调整字号、翻译和逐字高亮。下拉或按 Esc 收起。'),
        ],
        [
          t('播放队列'),
          t('在播放器右下角打开队列，点击歌曲播放，点「…」移出队列。清空待播歌曲会保留当前歌曲和之前的曲目。'),
        ],
        [t('随机与循环'), t('交叉箭头切换随机顺序，环形箭头依次切换顺序播放、列表循环和单曲循环。')],
        [t('同步歌词'), t('点底栏的歌词图标。带时间轴的歌词会跟随播放高亮，点击某行可跳到对应位置。')],
        [
          t('歌词校准'),
          t('在歌词面板用 + 或 − 每次调整 100 毫秒，试听确认后点保存。保存的是你的个人偏移，其他人未单独校准时会跟随大家投票的中位数。'),
        ],
        [t('键盘快捷键'), t('空格播放或暂停，← / → 快退或快进 5 秒，Shift + ← / → 切换上一首或下一首。')],
      ],
    },
    {
      title: t('连接客户端'),
      intro: t('在首页点击「打开 App」或使用 App 扫描二维码即可登录。'),
      link: ['overview', t('前往首页')],
      rows: [],
    },
    {
      title: t('常见问题'),
      intro: t('遇到播放、同步或安装问题时，先检查网络和登录状态。'),
      rows: [
        me.demoMode
          ? [
              t('搜索不到歌曲'),
              t('演示模式只检索本地曲库。'),
            ]
          : [
              t('搜不到歌曲'),
              t('试试在搜索框上方切换音源范围。若提示搜索过于频繁，请稍后重试。'),
            ],
        [
          t('歌单里有灰色曲目'),
          t('歌曲可能尚未下载或本地文件已删除。等入库后刷新歌单，或在曲库里检查歌曲。'),
        ],
        [
          t('找不到歌词'),
          t('收藏或加入歌单的歌曲通常要等元数据整理后再匹配。也可以稍后在歌词页手动匹配或上传。'),
        ],
        [
          t('刷新后队列不见了'),
          t('队列保存在当前浏览器并按用户名区分。清除网站数据、使用无痕模式或更换设备可能导致无法恢复。'),
        ],
        [
          t('找不到安装按钮'),
          t('请用 HTTPS 在系统浏览器中打开本站。若浏览器没有提供一键安装，可按上方设备说明手动添加。'),
        ],
      ],
    },
  ]
  if (me.isAdmin)
    guides.push({
      title: t('管理员维护'),
      intro: t('这些设置会影响共享曲库，修改前请确认影响范围。'),
      link: ['sources', t('管理音源')],
      rows: [
        [t('音源'), t('管理插件、启用音源、设置默认音源顺序与代理。')],
        [
          t('模型与刮削'),
          t('填写接口地址和 API Key，在模型 ID 下拉框中搜索或直接输入。测试成功后保存。已锁定的歌曲会跳过自动刮削。'),
        ],
        [
          t('自动整理'),
          t('每 5 分钟检查已下载的歌曲。启用模型时先刮削，再按艺人和专辑归档。模型不可用时先按现有标签归档。已有本地音乐只在手动整理全库时移动。'),
        ],
        [
          t('定时任务'),
          t('按服务器当地时间，03:00 扫描暂存区，04:00 补刮削元数据，05:00 补全歌词。'),
        ],
      ],
    })
  const term = query.trim().toLowerCase()
  const matches = guides.filter((g) =>
    [g.title, g.intro, ...g.rows.flat()].some((v) => v.toLowerCase().includes(term)),
  )
  const copy = async (value: string) => {
    if (await copyText(value)) message.success(t('已复制'))
    else message.warning(t('复制失败，请手动选择文字'))
  }
  return (
    <div className="help-page">
      <Card className="install-card">
        <Flex gap={16} align="center" wrap>
          <img src="/icon-192.png" alt="" width={60} height={60} />
          <div style={{ flex: '1 1 180px' }}>
            <Typography.Title level={4} style={{ margin: 0 }}>
              {install === 'installed' ? t('已安装 Mingyu') : t('把音乐放到主屏幕')}
            </Typography.Title>
            <Typography.Text type="secondary">
              {t('安装后可从桌面独立启动，搜索和播放仍需联网。')}
            </Typography.Text>
          </div>
          {install === 'ready' && (
            <Button
              shape="round"
              type="primary"
              icon={<DownloadOutlined />}
              onClick={() => void installApp().catch(() => message.warning(t('请使用浏览器菜单安装')))}
            >
              {t('安装应用')}
            </Button>
          )}
        </Flex>
        {install !== 'installed' && (
          <div className="install-steps">
            <div>
              <strong>iPhone / iPad</strong>
              {t('用 Safari 打开本站，点「分享」→「添加到主屏幕」。如果出现「作为 Web App 打开」，请开启它。')}
            </div>
            <div>
              <strong>Android</strong>
              {t('在 Chrome 菜单中选择「添加到主屏幕」→「安装」。')}
            </div>
            <div>
              <strong>{t('电脑')}</strong>
              {t('在 Chrome 或 Edge 地址栏点安装图标。Mac 上也可在 Safari 的「文件」菜单中选「添加到程序坞」。')}
            </div>
          </div>
        )}
      </Card>
      <Input
        size="large"
        prefix={<SearchOutlined />}
        allowClear
        placeholder={me.demoMode ? t('搜索使用帮助') : t('搜索帮助，例如：随机、歌词、令牌、音源')}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
      {matches.length ? (
        <Collapse
          key={term ? 'search' : 'browse'}
          defaultActiveKey={[guides[0].title]}
          activeKey={term ? matches.map((g) => g.title) : undefined}
          items={matches.map((g) => ({
            key: g.title,
            label: <strong>{g.title}</strong>,
            children: (
              <>
                <p>{g.intro}</p>
                {g.rows.map(([name, detail]) => (
                  <div key={name} className="guide-row">
                    <div>
                      {g.copy && name !== t('链接或 ID') ? (
                        <Button
                          type="text"
                          size="small"
                          title={t('复制示例')}
                          onClick={() => void copy(name)}
                        >
                          <code>{name}</code>
                          <CopyOutlined />
                        </Button>
                      ) : (
                        <strong>{name}</strong>
                      )}
                    </div>
                    <div>{detail}</div>
                  </div>
                ))}
                {g.link && (
                  <Button className="guide-link" onClick={() => onNavigate(g.link![0])}>
                    {g.link[1]} →
                  </Button>
                )}
              </>
            ),
          }))}
        />
      ) : (
        <Empty description={t('没有找到相关帮助，试试其他关键词')} />
      )}
    </div>
  )
}
