import { en as common } from './common'
import { en as auth } from './auth'
import { en as listening } from './listening'
import { en as library } from './library'
import { en as player } from './player'
import { en as lyrics } from './lyrics'
import { en as admin } from './admin'
import { en as help } from './help'
import { en as precision } from './precision'

export const messages: Record<string, string> = {
  ...auth,
  ...listening,
  ...library,
  ...player,
  ...lyrics,
  ...admin,
  ...help,
  ...precision,
  ...common,
}
