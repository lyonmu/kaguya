import { useEffect, useRef, useState } from 'react'
import { Alert, App, Button, Card, Empty, Input, Modal, Skeleton, Space, Switch, Tag, Typography } from 'antd'
import { PlusIcon } from '@phosphor-icons/react'
import { GlassPrimaryButton } from '../../components/GlassPrimaryButton'
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import { deleteSkill, fetchSkill, setSkillEnabled } from './api'
import { SkillInstallDialog } from './SkillInstallDialog'
import { skillSourceLabels, skillSourceRoots } from './types'
import type { SkillDetail, SkillItem, SkillSource } from './types'
import { useSkills } from './useSkills'

const statusLabels = { active: '生效', disabled: '已停用', shadowed: '被同名项覆盖', invalid: '格式异常' }
const statusColors = { active: 'success', disabled: 'default', shadowed: 'warning', invalid: 'error' }

export function SkillManager({ projectId }: { projectId?: string }) {
  const { message } = App.useApp()
  const { data, error, loading, refresh } = useSkills(projectId)
  const [search, setSearch] = useState('')
  const [install, setInstall] = useState<'create' | 'import' | SkillItem>()
  const [detail, setDetail] = useState<{ item: SkillItem; remove: boolean }>()
  const [detailState, setDetailState] = useState<{ request: NonNullable<typeof detail>; preview?: SkillDetail; error?: string }>()
  const preview = detailState?.request === detail ? detailState?.preview : undefined
  const previewError = detailState?.request === detail ? detailState?.error : undefined
  const [busy, setBusy] = useState<Set<string>>(new Set())
  const operations = useRef(new Map<string, AbortController>())

  useEffect(() => {
    const pending = operations.current
    return () => { pending.forEach(controller => controller.abort()); pending.clear() }
  }, [])

  useEffect(() => {
    if (!detail) return
    const controller = new AbortController()
    void fetchSkill(detail.item.id, projectId, controller.signal).then(value => {
      if (!controller.signal.aborted) setDetailState({ request: detail, preview: value })
    }).catch(err => {
      if (!controller.signal.aborted) setDetailState({ request: detail, error: err instanceof Error ? err.message : 'Skill 详情加载失败' })
    })
    return () => controller.abort()
  }, [detail, projectId])

  const mutate = async (id: string, action: (signal: AbortSignal) => Promise<void>) => {
    if (operations.current.has(id)) return
    const controller = new AbortController()
    operations.current.set(id, controller)
    setBusy(new Set(operations.current.keys()))
    try {
      await action(controller.signal)
    } catch (err) {
      if (!controller.signal.aborted) void message.error(err instanceof Error ? err.message : 'Skill 操作失败')
    } finally {
      operations.current.delete(id)
      if (!controller.signal.aborted) {
        refresh()
        setBusy(new Set(operations.current.keys()))
      }
    }
  }

  const toggle = (item: SkillItem, enabled: boolean) => mutate(item.id, async signal => {
    await setSkillEnabled(item.id, enabled, projectId, signal)
    if (!signal.aborted) void message.success(enabled ? 'Skill 已启用，从下一轮生效' : 'Skill 已停用，从下一轮生效')
  })

  const remove = () => {
    if (!preview?.revision) return
    return mutate(preview.id, async signal => {
      try {
        const result = await deleteSkill(preview.id, preview.revision, projectId, signal)
        if (!signal.aborted) {
          if (result.cleanup_failed) void message.warning('Skill 已移除，隔离目录清理失败')
          else void message.success('Skill 已删除')
        }
      } finally {
        if (!signal.aborted) setDetail(undefined)
      }
    })
  }

  const groups: SkillSource[] = projectId ? ['project'] : ['user', 'shared']
  const query = search.trim().toLowerCase()
  const matches = data?.items.filter(item => `${item.name}\n${item.description}\n${item.relative_dir}`.toLowerCase().includes(query)) ?? []

  const searchField = <Input aria-label="搜索 Skill" placeholder="搜索 Skill" allowClear className={projectId ? 'max-w-[280px]' : 'max-w-[520px]'} value={search} onChange={event => setSearch(event.target.value)} />
  const actions = <Space wrap>
    <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>刷新</Button>
    <Button onClick={() => setInstall('import')}>导入</Button>
    {projectId
      ? <Button type="primary" icon={<PlusOutlined />} onClick={() => setInstall('create')}>新建</Button>
      : <GlassPrimaryButton icon={<PlusIcon aria-hidden />} onClick={() => setInstall('create')}>新建</GlassPrimaryButton>}
  </Space>
  const list = <>
    <p className="text-sm text-k-text-muted">{projectId ? '在此停用将影响本项目的所有会话。' : '全局启用状态适用于所有使用该 Skill 的会话，包括新会话。'}</p>
    {error && <Alert type="error" title={error} showIcon className="mb-3" />}
    {data?.diagnostics.map(item => <Alert key={item.root} type="warning" title={`${item.root} · ${item.message}`} showIcon className="mb-3" />)}
    {loading && !data && <Skeleton active />}
    {data && groups.map(source => {
      const entries = matches.filter(item => item.source === source)
      return <section key={source} className="mb-5" aria-label={skillSourceLabels[source]}>
        <h3 className="mb-2 mt-0 text-sm font-semibold text-k-text">
          {skillSourceLabels[source]} <Typography.Text type="secondary" code>{source === 'project' ? '.skill/ · .Skill/' : skillSourceRoots[source]}</Typography.Text>
        </h3>
        {entries.length === 0 ? <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={query ? '没有匹配的 Skill' : '暂无 Skill'} /> :
          <ul className="m-0 list-none divide-y divide-k-border-soft p-0">
            {entries.map(item => <li key={item.id} className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 flex-1">
                <Space size={5} wrap>
                  <Button type="link" className="h-auto px-0!" onClick={() => setDetail({ item, remove: false })}>{item.name}</Button>
                  <Tag color={statusColors[item.status]}>{statusLabels[item.status]}</Tag>
                </Space>
                <div className="wrap-anywhere text-sm text-k-text-muted">{item.description}</div>
                <Typography.Text type="secondary" code className="wrap-anywhere">{item.relative_dir}</Typography.Text>
                {item.diagnostic && <div className="mt-1 text-xs text-k-text-muted">{item.diagnostic.message}</div>}
                {item.shadowed_by && <div className="mt-1 text-xs text-k-text-muted">生效项位于 {skillSourceLabels[item.shadowed_by.source]} · {item.shadowed_by.relative_dir}</div>}
              </div>
              <Space>
                <Switch aria-label={`启用 ${item.name} · ${item.relative_dir}`} checked={item.enabled} loading={busy.has(item.id)}
                  disabled={item.status === 'invalid' && !item.enabled} onChange={enabled => void toggle(item, enabled)} />
                {item.can_delete && <Button danger type="text" onClick={() => setDetail({ item, remove: true })}>删除</Button>}
                {source === 'shared' && item.status !== 'invalid' && <Button type="text" onClick={() => setInstall(item)}>复制</Button>}
              </Space>
            </li>)}
          </ul>}
      </section>
    })}
    <Typography.Text type="secondary">启停从下一轮生效。</Typography.Text>
  </>
  return <>
    {projectId ? <>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">{searchField}{actions}</div>
      {list}
    </> : <>
      <div className="ai-panel-heading"><h2 className="lunar-page-title">Skill 管理</h2>{actions}</div>
      {searchField}
      <p className="mt-2 mb-3 text-sm text-k-text-muted">管理普通会话和项目会话共用的 Skill。</p>
      <Card>{list}</Card>
    </>}
    {install && <SkillInstallDialog projectId={projectId} action={install} onClose={() => setInstall(undefined)} onSaved={refresh} />}
    {detail && <Modal open title={detail.remove ? `删除 ${detail.item.name}？` : detail.item.name}
      onCancel={() => setDetail(undefined)} footer={detail.remove ? undefined : null} okText="删除" cancelText="取消"
      okButtonProps={{ danger: true, disabled: !preview?.revision }} confirmLoading={busy.has(detail.item.id)} onOk={remove}>
      <Typography.Paragraph code>{detail.item.relative_dir}{detail.remove ? '/' : '/SKILL.md'}</Typography.Paragraph>
      {previewError ? <Alert type="error" title={previewError} showIcon /> : !preview ? <Skeleton active /> : <>
        {preview.diagnostic && <Alert type={preview.status === 'invalid' ? 'warning' : 'info'} title={preview.diagnostic.message} showIcon className="mb-3" />}
        {detail.remove ? <>
          <Typography.Paragraph>删除会移除这个目录和其中的附件。</Typography.Paragraph>
          {preview.fallback && <Typography.Paragraph type="secondary">下一轮可使用 {skillSourceLabels[preview.fallback.source]} 中的 {preview.fallback.relative_dir}。</Typography.Paragraph>}
        </> : preview.document && <pre className="max-h-[55vh] overflow-auto whitespace-pre-wrap wrap-anywhere text-sm text-k-text">{preview.document}</pre>}
      </>}
    </Modal>}
  </>
}
