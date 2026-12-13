import { MEMORY_ENABLED } from './app/features'
import { lazy, Suspense, useMemo, useState } from 'react'
import { App as AntdApp, ConfigProvider, Spin } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import { useColorMode } from './app/colorMode'
import { createKaguyaTheme } from './app/theme'
import { AppLayout } from './components/layout/AppLayout'
import type { SystemPage } from './components/layout/AppLayout'
import { ChatProvider } from './features/chat/ChatProvider'
import { ChatPage } from './pages/chat/ChatPage'

const MessageChannelsPage = lazy(() => import('./pages/system/MessageChannelsPage').then(module => ({ default: module.MessageChannelsPage })))
const TokenUsagePage = lazy(() => import('./pages/system/TokenUsagePage').then(module => ({ default: module.TokenUsagePage })))
const AIConfigurationPage = lazy(() => import('./pages/system/AIConfigurationPage').then(module => ({ default: module.AIConfigurationPage })))

const SystemInfoPage = lazy(() => import('./pages/system/SystemInfoPage').then(module => ({ default: module.SystemInfoPage })))

const MemoryPage = lazy(() => import('./pages/memory/MemoryPage').then(module => ({ default: module.MemoryPage })))

function App() {
  const { colorMode, colorPreference, setColorPreference } = useColorMode()
  const [currentPage, setCurrentPage] = useState<SystemPage>('chat')
  const [channelHistory, setChannelHistory] = useState<string>()
  const theme = useMemo(() => createKaguyaTheme(colorMode), [colorMode])

  return (
    <ConfigProvider locale={zhCN} theme={theme}>
      <AntdApp>
        <ChatProvider>
          <AppLayout
            workspace={<ChatPage channelHistory={channelHistory} onOpened={() => setChannelHistory(undefined)} />}
            colorPreference={colorPreference}
            currentPage={currentPage}
            onPageChange={setCurrentPage}
            onColorPreferenceChange={setColorPreference}
          >
            <Suspense fallback={<div className="grid h-full place-items-center"><Spin /></div>}>
              {currentPage === 'token-usage' ? (
                <TokenUsagePage />
              ) : currentPage === 'message-channels' ? (
                <MessageChannelsPage onConfigure={() => setCurrentPage('ai-providers')} onHistory={id => {
                  setChannelHistory(id)
                  setCurrentPage('chat')
                }} />
              ) : currentPage === 'system-info' ? (
                <SystemInfoPage />
              ) : MEMORY_ENABLED && currentPage === 'memory' ? (
                <MemoryPage />
              ) : (
                <AIConfigurationPage />
              )}
            </Suspense>
          </AppLayout>
        </ChatProvider>
      </AntdApp>
    </ConfigProvider>
  )
}

export default App
