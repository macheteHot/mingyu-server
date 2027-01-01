import { t } from './i18n'

const capabilityLabels: Record<string, string> = {
  'source.search': '歌曲搜索',
  'source.resolve': '链接解析',
  'source.meta': '歌曲详情',
  'source.stream': '音频播放',
  'source.lyrics': '音源自带歌词',
  'source.thumbnail': '封面图片',
  'lyrics.search': '歌词搜索',
  'lyrics.generate': '歌词生成',
  'metadata.search': '元数据搜索',
  'artist.avatar': '歌手头像',
}

export function capabilityLabel(capability: string) {
  const key = capabilityLabels[capability]
  return key ? t(key) : capability
}
