import { Children, isValidElement, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { CheckOutlined, CopyOutlined } from '@ant-design/icons'
import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { copyText, desktopApiBase, openExternal } from '../../../platform/host'
import { MermaidBlock } from './MermaidBlock'

export function CopyButton({ text, label = '复制代码', visibleLabel = '复制' }: { text: string; label?: string; visibleLabel?: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'error'>('idle')
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  const copy = async () => {
    try {
      await copyText(text)
      setState('copied')
    } catch { setState('error') }
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setState('idle'), 2500)
  }
  return <button type="button" className="chat-copy" onClick={() => void copy()} aria-label={label} title={state === 'error' ? '复制失败，请选择文本后手动复制' : label}>
    {state === 'copied' ? <CheckOutlined /> : <CopyOutlined />}<span aria-live="polite">{state === 'copied' ? '已复制' : state === 'error' ? '复制失败' : visibleLabel}</span>
  </button>
}

export function CodeBlock({ code, language = 'text', copyable = true }: { code: string; language?: string; copyable?: boolean }) {
  const [highlighted, setHighlighted] = useState<{ source: string; language: string; html: string }>()
  useEffect(() => {
    if (language === 'text' || language === 'output' || code.length > 50000) return
    let active = true
    const timer = setTimeout(() => {
      void import('../highlight').then(({ highlightCode }) => {
        const html = highlightCode(code, language)
        if (active && html !== undefined) setHighlighted({ source: code, language, html })
      }).catch(() => { /* Plain text remains readable if the optional chunk cannot load. */ })
    }, 100)
    return () => { active = false; clearTimeout(timer) }
  }, [code, language])
  const html = highlighted?.source === code && highlighted.language === language ? highlighted.html : undefined
  return <div className="chat-code-block">
    <div className="chat-code-header"><span>{language}</span>{copyable && <CopyButton text={code} />}</div>
    <pre tabIndex={0} aria-label={`${language} 代码`}><code>{html === undefined ? code : <span dangerouslySetInnerHTML={{ __html: html }} />}</code></pre>
  </div>
}

function textContent(node: ReactNode): string {
  return Children.toArray(node).map(child => {
    if (typeof child === 'string' || typeof child === 'number') return String(child)
    return isValidElement<{ children?: ReactNode }>(child) ? textContent(child.props.children) : ''
  }).join('')
}

function MarkdownImage({ src, alt }: { src?: string; alt?: string }) {
  const [approvedSource, setApprovedSource] = useState<string>()
  // Model-generated URLs may contain conversation data. Never fetch them automatically.
  if (!src) return <span>{alt}</span>
  if (approvedSource !== src) return <button type="button" className="chat-image-load" title={src} onClick={() => setApprovedSource(src)}>加载图片{alt ? `：${alt}` : ''}</button>
  return <img src={src} alt={alt ?? ''} referrerPolicy="no-referrer" />
}

export function ExternalLink({ href, children }: { href?: string; children?: ReactNode }) {
  return <a role="link" href={desktopApiBase().ok ? href : undefined} target="_blank" rel="noopener noreferrer"
    onAuxClick={event => event.preventDefault()} onClick={event => {
      event.preventDefault()
      if (!href) return
      void openExternal(href).catch(() => { /* 打开失败时保持当前页面 */ })
    }}>{children}</a>
}

export function Markdown({ text, streaming = false }: { text: string; streaming?: boolean }) {
  const components = useMemo<Components>(() => ({
    pre: ({ children }) => {
      const child = Children.toArray(children)[0]
      const language = isValidElement<{ className?: string }>(child) ? child.props.className?.replace(/^language-/, '') : undefined
      const code = textContent(children).replace(/\n$/, '')
      return language?.toLowerCase() === 'mermaid' ? <MermaidBlock code={code} streaming={streaming} /> : <CodeBlock code={code} language={language} />
    },
    table: ({ children }) => <div className="chat-table-scroll" tabIndex={0} aria-label="表格"><table>{children}</table></div>,
    a: ExternalLink,
    img: MarkdownImage,
  }), [streaming])
  return <div className="chat-markdown"><ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>{text}</ReactMarkdown></div>
}
