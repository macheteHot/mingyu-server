import { Tag } from 'antd'
import { useT } from './i18n'

export type SongQualityInfo = {
  status?: string
  verdict?: string
  confidence?: number
  cutoffHz?: number
  nyquistHz?: number
  sampleRate?: number
  bitDepth?: number
  effectiveBitDepth?: number
  bitRate?: number
  codec?: string
  reasons?: string[]
  metrics?: Record<string, unknown>
  analyzedAt?: string
  error?: string
}

export const QUALITY_REASON_KEYS: Record<string, string> = {
  low_bitrate: '低码率',
  high_bitrate_lowpass: '高码率有损文件存在明显低通截止',
  rolloff_early: '高频滚降偏早',
  old_recording_rolloff: '老录音高频自然滚降',
  lossy_codec_in_lossless_container: '无损后缀内实际编码为有损格式',
  upsampled_empty_high_band: '高采样率文件在原始频段以上基本没有能量，疑似升频',
  cutoff_low: '高频截止偏低',
  high_band_empty: '高频能量明显偏低',
  bit_depth_padding: '高标称位深文件中有效位深仅约 16-bit',
}

export function songQualityText(quality?: SongQualityInfo | null): string {
  if (!quality) return ''
  if (quality.status === 'queued' || quality.status === 'running') return '待检测'
  if (quality.status === 'failed') return '检测失败'
  switch (quality.verdict) {
    case 'genuine':
      return '正常'
    case 'suspicious':
      return '疑似'
    case 'fake_lossless':
      return '疑似假无损'
    case 'fake_bitrate':
      return '疑似假高码率'
    case 'upsampled':
      return '疑似升频'
    case 'fake_bitdepth':
      return '疑似假位深'
    case 'low_bitrate':
      return '低码率'
  }
  return ''
}

export function songQualityColor(quality?: SongQualityInfo | null): string | undefined {
  if (!quality) return undefined
  if (quality.status === 'failed') return 'red'
  if (quality.status === 'queued' || quality.status === 'running') return 'blue'
  switch (quality.verdict) {
    case 'genuine':
      return 'green'
    case 'suspicious':
      return 'gold'
    case 'fake_lossless':
    case 'fake_bitrate':
    case 'fake_bitdepth':
    case 'upsampled':
      return 'red'
    case 'low_bitrate':
      return undefined
  }
  return undefined
}

export default function SongQualityTag({
  quality,
  hideGenuine = false,
}: {
  quality?: SongQualityInfo | null
  hideGenuine?: boolean
}) {
  const t = useT()
  const text = songQualityText(quality)
  if (!text) return null
  if (hideGenuine && quality?.status === 'done' && quality.verdict === 'genuine') return null
  return <Tag color={songQualityColor(quality)}>{t(text)}</Tag>
}
