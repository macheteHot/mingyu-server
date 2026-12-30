import { useState, type ReactNode } from 'react'
import {
  ApiOutlined,
  ArrowLeftOutlined,
  AudioOutlined,
  StarOutlined,
  HistoryOutlined,
  HomeOutlined,
  DashboardOutlined,
  FileTextOutlined,
  FolderOpenOutlined,
  CustomerServiceOutlined,
  LogoutOutlined,
  MenuOutlined,
  PictureOutlined,
  QuestionCircleOutlined,
  RobotOutlined,
  SearchOutlined,
  SoundOutlined,
  TeamOutlined,
  ThunderboltOutlined,
  TranslationOutlined,
  UnorderedListOutlined,
  UserOutlined,
  WarningOutlined,
} from '@ant-design/icons'
import {
  Button,
  Drawer,
  Flex,
  Grid,
  Layout as AntLayout,
  Menu,
  Popconfirm,
  Select,
  Typography,
  type MenuProps,
} from 'antd'
import Avatar from './Avatar'
import AppHandoffCard from './AppHandoff'
import { logout } from './logout'
import { useLang, useT, type Lang } from './i18n'
import { palette } from './theme'
import { ReadOnlyNotice } from './Music'
import type { Me } from './types'

function LanguageSelect() {
  const t = useT()
  const { lang, changeLang } = useLang()
  return (
    <div className="sider-lang">
      <Select<Lang>
        value={lang}
        onChange={(value) => changeLang(value)}
        prefix={<TranslationOutlined />}
        options={[
          { label: '中文', value: 'zh' },
          { label: 'English', value: 'en' },
        ]}
        style={{ width: '100%' }}
        aria-label={t('界面语言')}
      />
    </div>
  )
}

export type Section =
  | 'overview'
  | 'dashboard'
  | 'favorites'
  | 'history'
  | 'search'
  | 'library'
  | 'libraryAdmin'
  | 'artistsAdmin'
  | 'albumsAdmin'
  | 'songsAdmin'
  | 'lowBitrateAdmin'
  | 'songIssuesAdmin'
  | 'playlists'
  | 'fm'
  | 'profile'
  | 'users'
  | 'ai'
  | 'clean'
  | 'lyrics'
  | 'sources'
  | 'plugins'
  | 'help'

type Props = {
  me: Me
  section: Section
  onSelect: (s: Section) => void
  children: ReactNode
}

type NavItem = { id: Section; label: string; icon: ReactNode }
type NavGroup = { title: string; items: NavItem[] }

// Admin pages are a separate backend; regular users never see them and admins
// reach them only after explicitly switching from the normal web player.
export const adminSections: Section[] = [
  'dashboard',
  'libraryAdmin',
  'artistsAdmin',
  'albumsAdmin',
  'songsAdmin',
  'lowBitrateAdmin',
  'songIssuesAdmin',
  'lyrics',
  'clean',
  'sources',
  'plugins',
  'ai',
  'users',
]
export const isAdminSection = (section: Section) => adminSections.includes(section)

export default function Layout({ me, section, onSelect, children }: Props) {
  const t = useT()
  const userGroups: NavGroup[] = [
    {
      title: t('发现音乐'),
      items: [
        { id: 'overview', label: t('首页'), icon: <HomeOutlined /> },
        { id: 'search', label: t('搜索'), icon: <SearchOutlined /> },
        { id: 'fm', label: t('私人 FM'), icon: <CustomerServiceOutlined /> },
      ],
    },
    {
      title: t('我的音乐'),
      items: [
        { id: 'favorites', label: t('我喜欢的音乐'), icon: <StarOutlined /> },
        { id: 'history', label: t('最近播放'), icon: <HistoryOutlined /> },
        { id: 'library', label: t('曲库'), icon: <FolderOpenOutlined /> },
        { id: 'playlists', label: t('我的歌单'), icon: <UnorderedListOutlined /> },
      ],
    },
    {
      title: t('账户'),
      items: [
        { id: 'profile', label: t('个人信息'), icon: <UserOutlined /> },
        { id: 'help', label: t('使用帮助'), icon: <QuestionCircleOutlined /> },
      ],
    },
  ]
  const adminGroups: NavGroup[] = [
    {
      title: t('内容维护'),
      items: [
        { id: 'dashboard', label: t('管理概览'), icon: <DashboardOutlined /> },
        { id: 'libraryAdmin', label: t('曲库管理'), icon: <FolderOpenOutlined /> },
        { id: 'artistsAdmin', label: t('歌手'), icon: <UserOutlined /> },
        { id: 'albumsAdmin', label: t('专辑'), icon: <PictureOutlined /> },
        { id: 'songsAdmin', label: t('歌曲'), icon: <UnorderedListOutlined /> },
        { id: 'lowBitrateAdmin', label: t('低码率管理'), icon: <AudioOutlined /> },
        { id: 'songIssuesAdmin', label: t('错误歌曲处理'), icon: <WarningOutlined /> },
        { id: 'lyrics', label: t('歌词'), icon: <FileTextOutlined /> },
        { id: 'clean', label: t('刮削'), icon: <ThunderboltOutlined /> },
        { id: 'sources', label: t('音源'), icon: <SoundOutlined /> },
      ],
    },
    {
      title: t('系统'),
      items: [
        { id: 'ai', label: t('模型'), icon: <RobotOutlined /> },
        { id: 'plugins', label: t('插件'), icon: <ApiOutlined /> },
        { id: 'users', label: t('用户管理'), icon: <TeamOutlined /> },
      ],
    },
  ]
  const titles: Record<Section, { title: string; desc: string }> = {
    help: { title: t('使用帮助'), desc: t('安装应用、查找音乐、管理播放队列和连接客户端') },
    overview: { title: t('首页'), desc: t('继续上次的播放，或发现新音乐') },
    dashboard: { title: t('管理概览'), desc: t('曲库、下载任务与服务状态') },
    favorites: { title: t('我喜欢的音乐'), desc: t('收藏的歌曲、专辑和艺人') },
    history: { title: t('最近播放'), desc: t('每首歌曲保留最近一次播放时间和累计次数') },
    search: { title: t('搜索'), desc: t('搜索曲库和音源，也可以粘贴链接或 ID') },
    library: { title: t('曲库'), desc: t('浏览和搜索歌曲、歌手与专辑') },
    libraryAdmin: { title: t('曲库管理'), desc: t('扫描、整理、封面与歌手头像维护') },
    artistsAdmin: { title: t('歌手'), desc: t('编辑歌手资料、头像与合并歌手') },
    albumsAdmin: { title: t('专辑'), desc: t('编辑专辑封面与合并专辑') },
    songsAdmin: { title: t('歌曲'), desc: t('编辑歌曲信息、锁定、删除与批量编辑') },
    lowBitrateAdmin: { title: t('低码率管理'), desc: t('筛选并上传替换低码率歌曲') },
    songIssuesAdmin: { title: t('错误歌曲处理'), desc: t('处理客户端上报的歌曲错误，替换音频或删除') },
    playlists: { title: t('我的歌单'), desc: t('创建、编辑和整理个人歌单') },
    fm: {
      title: t('私人 FM'),
      desc: t('AI 推荐每天 06:00 更新'),
    },
    profile: { title: t('个人信息'), desc: t('账号资料、头像与音乐客户端令牌') },
    users: { title: t('用户管理'), desc: t('管理员、账号来源与删除') },
    ai: { title: t('模型'), desc: t('模型接口、调用用量与账户余额') },
    clean: { title: t('刮削'), desc: t('用模型批量刮削或手动修改歌曲信息') },
    lyrics: { title: t('歌词'), desc: t('歌词曲目、来源设置、补全任务与高精度生成') },
    sources: { title: t('音源'), desc: t('音源开关、顺序与搜索行为') },
    plugins: { title: t('插件'), desc: t('插件地址、Token、健康检查与能力') },
  }
  const meta = titles[section]
  const screens = Grid.useBreakpoint()
  const compact = screens.lg === false
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [loggingOut, setLoggingOut] = useState(false)
  const adminView = me.isAdmin && isAdminSection(section)
  const navGroups = adminView ? adminGroups : userGroups

  const items: MenuProps['items'] = navGroups.map((group) => ({
    key: group.title,
    type: 'group' as const,
    label: group.title,
    children: group.items.map((item) => ({
      key: item.id,
      label: item.label,
      icon: item.icon,
    })),
  }))

  const select = (next: Section) => {
    onSelect(next)
    setDrawerOpen(false)
  }

  const logoutAccount = async () => {
    setLoggingOut(true)
    try {
      await logout()
      window.location.assign('/')
    } catch {
      setLoggingOut(false)
    }
  }

  const nav = (
    <div className="sider-inner">
      <div
        className="brand"
        role="button"
        tabIndex={0}
        title={t('前往首页')}
        onClick={() => select('overview')}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault()
            select('overview')
          }
        }}
      >
        <img className="brand-mark" src="/favicon.svg" alt="" />
        Mingyu
        {adminView ? <span className="admin-badge">{t('管理后台')}</span> : null}
      </div>

      {!compact ? (
        <div className="sider-handoff">
          <AppHandoffCard mobile={false} />
        </div>
      ) : null}

      {adminView ? (
        <div className="admin-back-row">
          <Button
            type="text"
            block
            icon={<ArrowLeftOutlined />}
            onClick={() => select('overview')}
          >
            {t('返回播放页')}
          </Button>
        </div>
      ) : me.isAdmin ? (
        <div className="admin-back-row">
          <Button
            type="text"
            block
            className="admin-switch-btn"
            icon={<DashboardOutlined />}
            onClick={() => select('dashboard')}
          >
            {t('进入管理后台')}
          </Button>
        </div>
      ) : null}

      {!adminView ? (
        <Button
          type="text"
          block
          onClick={() => select('profile')}
          title={t('个人信息')}
          style={{ height: 'auto', padding: '6px 8px', textAlign: 'left' }}
        >
          <Flex align="center" gap={10} style={{ width: '100%', minWidth: 0 }}>
            <Avatar me={me} />
            <Flex vertical style={{ minWidth: 0, lineHeight: 1.25, textAlign: 'left' }}>
              <Typography.Text strong ellipsis>
                {me.username}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {me.isAdmin ? t('管理员') : t('普通用户')}
              </Typography.Text>
            </Flex>
          </Flex>
        </Button>
      ) : null}

      <Menu
        className="app-nav"
        theme="dark"
        mode="inline"
        items={items}
        selectedKeys={[section]}
        onClick={({ key }) => select(key as Section)}
      />
      <LanguageSelect />
      <Popconfirm
        title={t('退出登录')}
        description={t('确定要退出当前账号吗？')}
        okText={t('退出登录')}
        cancelText={t('取消')}
        okButtonProps={{ danger: true }}
        disabled={loggingOut}
        onConfirm={() => void logoutAccount()}
      >
        <Button type="text" icon={<LogoutOutlined />} loading={loggingOut} title={t('退出登录')}>
          {t('退出登录')}
        </Button>
      </Popconfirm>
    </div>
  )

  return (
    <AntLayout style={{ minHeight: '100dvh' }}>
      {compact ? (
        <Drawer
          placement="left"
          size={248}
          open={drawerOpen}
          onClose={() => setDrawerOpen(false)}
          closable={false}
          styles={{
            body: { padding: 0, background: palette.panel },
            wrapper: { background: palette.panel },
          }}
        >
          {nav}
        </Drawer>
      ) : (
        <AntLayout.Sider
          className="app-sider"
          width={224}
          theme="dark"
          style={{ position: 'sticky', top: 0, height: '100dvh' }}
        >
          {nav}
        </AntLayout.Sider>
      )}

      <AntLayout style={{ minWidth: 0 }}>
        <AntLayout.Content
          className={section === 'playlists' ? 'app-content app-content-fill' : 'app-content'}
        >
          {compact ? (
            <Flex align="center" gap={10} className="mobile-topbar">
              <Button
                type="text"
                icon={<MenuOutlined />}
                onClick={() => setDrawerOpen(true)}
                aria-label={t('打开菜单')}
              />
              <button
                type="button"
                className="mobile-brand"
                title={t('前往首页')}
                onClick={() => select('overview')}
              >
                <img className="brand-mark" src="/favicon.svg" alt="" />
                <Typography.Text strong>{adminView ? t('管理后台') : 'Mingyu'}</Typography.Text>
              </button>
            </Flex>
          ) : null}
          <div className={`page-head page-${section}`}>
            <Typography.Title level={4} style={{ margin: 0 }}>
              {meta.title}
            </Typography.Title>
            <Typography.Paragraph type="secondary" style={{ margin: '4px 0 0' }}>
              {meta.desc}
            </Typography.Paragraph>
          </div>
          <ReadOnlyNotice />
          {children}
        </AntLayout.Content>
      </AntLayout>
    </AntLayout>
  )
}
