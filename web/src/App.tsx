import { lazy, Suspense, useCallback, useEffect, useState } from 'react'
import './music.css'
import { Flex, Spin, Typography } from 'antd'
import { api } from './api'
import Layout, { isAdminSection, type Section } from './Layout'
import Overview from './Overview'
import { MusicProvider } from './Music'
import Listening from './Listening'
import { PlayerProvider } from './player'
import { navigate, sectionFromPath, sectionPaths, useLocation } from './router'
import { useT } from './i18n'
import type { AuthMode, Boot, Me } from './types'
import type { V1ServerInfo, V1UserProfile } from './v1'

const AI = lazy(() => import('./AI'))
const Help = lazy(() => import('./Help'))
const Login = lazy(() => import('./Login'))
const Register = lazy(() => import('./Register'))
const Rebind = lazy(() => import('./Rebind'))
const QRLoginConfirm = lazy(() => import('./QRLoginConfirm'))
const Clean = lazy(() => import('./Clean'))
const Library = lazy(() => import('./Library'))
const LibraryAdmin = lazy(() => import('./LibraryAdmin'))
const AdminArtists = lazy(() => import('./AdminArtists'))
const AdminAlbums = lazy(() => import('./AdminAlbums'))
const AdminSongs = lazy(() => import('./AdminSongs'))
const LowBitrate = lazy(() => import('./LowBitrate'))
const SongIssues = lazy(() => import('./SongIssues'))
const Lyrics = lazy(() => import('./Lyrics'))
const Playlists = lazy(() => import('./Playlists'))
const FM = lazy(() => import('./FM'))
const Profile = lazy(() => import('./Profile'))
const Search = lazy(() => import('./Search'))
const Sources = lazy(() => import('./Sources'))
const Plugins = lazy(() => import('./Plugins'))
const Users = lazy(() => import('./Users'))

const defaultBoot: Boot = {
  devMode: false,
  demoMode: false,
  authMode: 'builtin',
  builtin: false,
  registrationEnabled: false,
  inviteRequired: true,
  passkeyEnabled: false,
  totpEnabled: false,
  recoveryEnabled: false,
}

function centeringFallback() {
  return (
    <Flex className="center-page" vertical align="center" justify="center" gap={12}>
      <Spin size="large" />
    </Flex>
  )
}

export default function App() {
  const t = useT()
  const [me, setMe] = useState<Me | null>(null)
  const [boot, setBoot] = useState<Boot>(defaultBoot)
  const [loading, setLoading] = useState(true)
  const location = useLocation()
  const path = location.split('?')[0]
  const resolved = sectionFromPath(path)
  const section: Section = resolved ?? 'overview'
  const go = useCallback((next: Section) => navigate(sectionPaths[next]), [])

  const refresh = useCallback(async () => {
    let nextBoot: Boot = defaultBoot
    try {
      const info = await api<V1ServerInfo>('/api/v1/server/info')
      const auth = info.auth
      const devMode = Boolean(auth?.devMode)
      const demoMode = Boolean(auth?.demoMode) || auth?.mode === 'demo'
      const builtin = Boolean(auth?.builtin) || auth?.mode === 'builtin'
      const authMode: AuthMode = auth?.mode ?? (devMode ? 'dev' : 'builtin')
      nextBoot = {
        devMode,
        demoMode,
        authMode,
        builtin,
        registrationEnabled: Boolean(auth?.registrationEnabled),
        inviteRequired: Boolean(auth?.inviteRequired),
        passkeyEnabled: Boolean(auth?.passkeyEnabled ?? builtin),
        totpEnabled: Boolean(auth?.totpEnabled ?? builtin),
        recoveryEnabled: Boolean(auth?.recoveryEnabled ?? builtin),
      }
      setBoot(nextBoot)
    } catch {
      setBoot(nextBoot)
    }
    try {
      const profile = await api<V1UserProfile>('/api/v1/me')
      setMe({
        username: profile.username,
        isAdmin: profile.admin,
        devMode: nextBoot.devMode,
        demoMode: nextBoot.demoMode,
        builtin: nextBoot.builtin,
        needsRebind: Boolean(profile.needsRebind),
        hasAvatar: profile.hasAvatar,
        avatarVersion: profile.avatarVersion ?? 0,
      })
    } catch {
      setMe(null)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void refresh()
  }, [refresh])

  useEffect(() => {
    if (path === '/register' || path === '/login' || path === '/qr-login') return
    if (path === '/' || !resolved) navigate(sectionPaths.overview, { replace: true })
  }, [path, resolved])

  useEffect(() => {
    if (me && (path === '/register' || path === '/login')) navigate(sectionPaths.overview, { replace: true })
  }, [me, path])

  useEffect(() => {
    if (me && isAdminSection(section) && !me.isAdmin) {
      navigate(sectionPaths.overview, { replace: true })
    }
  }, [me, section])

  if (loading)
    return (
      <Flex className="center-page" vertical align="center" justify="center" gap={12}>
        <Spin size="large" />
        <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>
      </Flex>
    )
  if (!me) {
    return (
      <Suspense fallback={centeringFallback()}>
        {path === '/register' ? (
          <Register boot={boot} onDone={refresh} />
        ) : path === '/qr-login' ? (
          <Login
            boot={boot}
            onDone={refresh}
            hint={t('请先登录你的账号，再确认电脑端扫码登录。')}
          />
        ) : (
          <Login boot={boot} onDone={refresh} />
        )}
      </Suspense>
    )
  }
  if (me.needsRebind)
    return (
      <Suspense fallback={centeringFallback()}>
        <Rebind boot={boot} onDone={refresh} />
      </Suspense>
    )
  if (path === '/qr-login') {
    return (
      <Suspense fallback={centeringFallback()}>
        <QRLoginConfirm me={me} />
      </Suspense>
    )
  }

  return (
    <MusicProvider key={me.username} me={me}>
      <PlayerProvider username={me.username}>
        <Layout me={me} section={section} onSelect={go}>
          <Suspense
            fallback={
              <Flex justify="center" style={{ padding: 48 }}>
                <Spin />
              </Flex>
            }
          >
            {section === 'overview' || section === 'history' || section === 'favorites' ? (
              <Listening key={section} section={section} />
            ) : null}
            {section === 'dashboard' && me.isAdmin ? <Overview onNavigate={go} admin /> : null}
            {section === 'help' ? <Help me={me} onNavigate={go} /> : null}
            {section === 'search' ? <Search /> : null}
            {section === 'library' ? <Library /> : null}
            {section === 'libraryAdmin' && me.isAdmin ? <LibraryAdmin /> : null}
            {section === 'artistsAdmin' && me.isAdmin ? <AdminArtists /> : null}
            {section === 'albumsAdmin' && me.isAdmin ? <AdminAlbums /> : null}
            {section === 'songsAdmin' && me.isAdmin ? <AdminSongs /> : null}
            {section === 'lowBitrateAdmin' && me.isAdmin ? <LowBitrate /> : null}
            {section === 'songIssuesAdmin' && me.isAdmin ? <SongIssues /> : null}
            {section === 'playlists' ? <Playlists /> : null}
            {section === 'fm' ? <FM /> : null}
            {section === 'profile' ? <Profile me={me} onUpdated={refresh} /> : null}
            {section === 'users' ? <Users /> : null}
            {section === 'ai' ? <AI /> : null}
            {section === 'clean' ? <Clean /> : null}
            {section === 'lyrics' ? <Lyrics /> : null}
            {section === 'sources' ? <Sources /> : null}
            {section === 'plugins' && me.isAdmin ? <Plugins /> : null}
          </Suspense>
        </Layout>
      </PlayerProvider>
    </MusicProvider>
  )
}
