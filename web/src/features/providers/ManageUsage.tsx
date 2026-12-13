import { App, Button } from 'antd'
import { openExternal } from '../../platform/host'

export function ManageUsage() {
  const { message } = App.useApp()
  return <Button type="link" size="small" onClick={() => {
    void openExternal('https://chatgpt.com/settings/usage').catch(() => message.error('无法打开 ChatGPT 用量设置'))
  }}>管理 ChatGPT 用量</Button>
}
