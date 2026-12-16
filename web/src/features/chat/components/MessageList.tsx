import { deliveryLabels } from "../../channels/status";
import { createContext, useContext, useLayoutEffect, useRef } from "react";
import { Alert, Spin, Tag } from "antd";
import { MessagePrimitive, ThreadPrimitive, useAuiState } from "@assistant-ui/react";
import { Markdown, CopyButton } from "./Markdown";
import { ActivityBlock } from "./ActivityBlock";
import { chatFailureMessage, isCanceledStatus, isCompleteStatus, isFailedStatus, isInterruptedStatus, isRunningStatus } from "../status";
import type { Approval, Block, Turn } from "../types";
import { userAvatar } from "../../../assets/avatars";
import { KaguyaAvatar } from "../../../components/KaguyaAvatar";
import { ApprovalCard } from "./ApprovalCard";
import { ReferenceDetails } from "./ReferenceDetails";
import { upsertApproval } from "../session";
import { skillSourceLabels } from "../../skills/types";

export function ContentBlock({ block, streaming = false, conversationId, turnIndex }: { block: Block; streaming?: boolean; conversationId?: string; turnIndex?: number }) {
 return block.type === 'text' ? <Markdown text={block.text ?? ''} streaming={streaming && block.phase !== 'block_end'} /> : <ActivityBlock block={block} streaming={streaming} conversationId={conversationId} turnIndex={turnIndex} />
}

interface Props {
  conversationId?: string;
  activeApprovalIds?: string[];
  liveApprovals?: Approval[];
  turns: Turn[];
  loading: boolean;
  streaming: boolean;
  page: number;
  totalPages: number;
  initialEnd: boolean;
  onContinue?: () => void;
  onRestoreReferences?: (turn: Turn) => Promise<void>;
  canRestoreReferences?: boolean;
  onPageChange: (page: number, fromEnd?: boolean) => Promise<void>;
}

export function MessageList({
  conversationId,
  activeApprovalIds = [],
  liveApprovals = [],
  turns,
  loading,
  streaming,
  page,
  totalPages,
  initialEnd,
  onPageChange,
  onContinue,
  onRestoreReferences,
  canRestoreReferences = false,
}: Props) {
  const rail = useRef<HTMLElement>(null);
  const viewport = useRef<HTMLDivElement>(null)
  const boundaryTime = useRef(0)
  const touchY = useRef(0)
  const boundary = (direction: -1 | 1) => {
    const element = viewport.current
    if (!element || loading || streaming || Date.now() - boundaryTime.current < 500) return
    if ((direction < 0 && element.scrollTop <= 0) || (direction > 0 && element.scrollTop + element.clientHeight >= element.scrollHeight - 1)) {
      boundaryTime.current = Date.now()
      void onPageChange(page + direction, direction < 0)
    }
  }
  useLayoutEffect(() => {
    const selected = rail.current?.querySelector<HTMLElement>(
      '[aria-current="page"]',
    );
    if (selected && rail.current)
      rail.current.scrollTop =
        selected.offsetTop - rail.current.clientHeight / 2;
  }, [page, totalPages]);
  return (
    <div className="chat-message-panel">
      {loading && (
        <div className="chat-history-loading" role="status">
          <Spin size="small" /> 加载对话…
        </div>
      )}
      {!loading && !turns.length && (
        <div className="chat-welcome">
          <div className="chat-welcome-logo">
            <KaguyaAvatar alt="" />
          </div>
          <h1>Kaguya</h1>
          <p>从一个问题，到一件完成的事。</p>
          <small>Enter 发送 · Shift + Enter 换行</small>

        </div>
      )}
      <ContinueContext.Provider value={{ onContinue: page === totalPages ? onContinue : undefined, streaming, loading, conversationId, activeApprovalIds, liveApprovals: page === totalPages ? liveApprovals : [], onRestoreReferences, canRestoreReferences }}>
        <ThreadPrimitive.Viewport ref={viewport} key={`${page}:${initialEnd}`} className="chat-messages" autoScroll={initialEnd} tabIndex={0}
          onWheel={event => { if (event.deltaY) boundary(event.deltaY < 0 ? -1 : 1) }}
          onTouchStart={event => { touchY.current = event.touches[0].clientY }}
          onTouchEnd={event => { const delta = touchY.current - event.changedTouches[0].clientY; if (Math.abs(delta) > 30) boundary(delta < 0 ? -1 : 1) }}
          onKeyDown={event => {
            if (event.target !== event.currentTarget) return
            if (event.key === 'PageUp' || event.key === 'ArrowUp') boundary(-1)
            if (event.key === 'PageDown' || event.key === 'ArrowDown') boundary(1)
          }}>
          <ThreadPrimitive.Messages components={{ UserMessage: RuntimeMessage, AssistantMessage: RuntimeMessage }} />
          <ThreadPrimitive.ScrollToBottom className="chat-scroll-bottom" aria-label="滚动到最新消息">↓ 最新消息</ThreadPrimitive.ScrollToBottom>
        </ThreadPrimitive.Viewport>
      </ContinueContext.Provider>
      {totalPages > 0 && (
        <nav ref={rail} className="chat-page-rail" aria-label="对话内容分页">
          {Array.from({ length: totalPages }, (_, index) => index + 1).map(
            (value) => (
              <button
                key={value}
                aria-label={`第 ${value} 页`}
                title={`第 ${value} / ${totalPages} 页`}
                aria-current={page === value ? "page" : undefined}
                disabled={loading || streaming}
                onClick={() => void onPageChange(value)}
              >
                <span />
              </button>
            ),
          )}
        </nav>
      )}
    </div>
  );
}

const ContinueContext = createContext<{ onContinue?: () => void; streaming: boolean; loading: boolean; conversationId?: string; activeApprovalIds: string[]; liveApprovals: Approval[]; onRestoreReferences?: (turn: Turn) => Promise<void>; canRestoreReferences: boolean }>({ streaming: false, loading: false, activeApprovalIds: [], liveApprovals: [], canRestoreReferences: false })
function RuntimeMessage() {
  const turn = useAuiState(state => state.message.metadata.custom.turn) as Turn
  const role = useAuiState(state => state.message.role)
  const isLast = useAuiState(state => state.message.isLast)
  const context = useContext(ContinueContext)
  // 本轮 SSE 状态覆盖历史快照；仅最新页的最后一轮接收，避免出现在旧轮次。
  let approvals = new Map(turn.approvals?.map(approval => [approval.approval_id, approval]))
  if (isLast) for (const approval of context.liveApprovals) approvals = upsertApproval(approvals, approval)
  const onContinue = isLast ? context.onContinue : undefined
  const streaming = context.streaming
  const running = isRunningStatus(turn.status)
  const progress = turn.progress
  const activity = progress?.stage === 'summary' ? `正在压缩上下文 · 第 ${progress.fragment} 段` : progress?.retry ? '正在重新连接模型' : '正在生成'
  const interrupted = isInterruptedStatus(turn.status)
  const canceled = isCanceledStatus(turn.status)
  const failed = isFailedStatus(turn.status)
  const incompleteMessage = turn.error || ((failed || interrupted) && chatFailureMessage(turn.finish_reason)) || (interrupted ? '本轮生成已中断，已保留已产生的内容。' : canceled ? '本轮已取消，已保留已产生的内容。' : failed ? '本轮生成失败，已保留已产生的内容。' : '')
  return (
          <MessagePrimitive.Root className="chat-message-wrap" data-role={role}>
            {role === "user" && isCompleteStatus(turn.status) && !!turn.compaction_count && (
              <div className="chat-compaction">已自动压缩上下文{turn.compaction_count > 1 && ` · ${turn.compaction_count} 次`}</div>
            )}
            {role === "user" && <article className="chat-message">
              <div className="chat-avatar">
                <img alt="用户头像" decoding="async" height={28} src={userAvatar.src} srcSet={userAvatar.srcSet} width={28} />
              </div>
              <div className="chat-message-body">
                <div className="chat-message-name">
                  你 · {new Date(turn.started_at).toLocaleString()}
                </div>
                <div className="chat-user-text">{turn.user_content}</div>
                <div className="chat-response-actions"><CopyButton label="复制提问" text={turn.user_content} /></div>
              </div>
            </article>}
            {role === "assistant" && <article className="chat-message">
              <div className="chat-avatar ai">
                <KaguyaAvatar />
              </div>
              <div className="chat-message-body">
                <div className="chat-message-name">
                  Kaguya {turn.model_name && `· ${turn.model_name}`}
                  {turn.channel_delivery && <Tag>{deliveryLabels[turn.channel_delivery] ?? "等待投递"}</Tag>}
                </div>
                {!!turn.skill_selections?.length && <div className="chat-reference-chips" aria-label="本轮 Skill">
                  {turn.skill_selections.map(item => <Tag key={item.id}>{item.name} · {skillSourceLabels[item.source]}</Tag>)}
                </div>}
                <ReferenceDetails summary={turn.reference_summary} disabled={streaming || context.loading} onRestore={!running && !isCompleteStatus(turn.status) && context.canRestoreReferences && context.onRestoreReferences ? () => void context.onRestoreReferences?.(turn) : undefined} />
                {turn.blocks.map((block, index) => (
                  <ContentBlock key={block.sequence ?? index} block={block} streaming={running} conversationId={context.conversationId} turnIndex={turn.turn_index} />
                ))}
                {[...approvals.values()].filter(approval => !context.activeApprovalIds.includes(approval.approval_id)).map(approval => (
                  <ApprovalCard key={approval.approval_id} approval={approval} />
                ))}
                {running && (
                  <div className="chat-muted" role="status">
                    <Spin size="small" /> {activity}{!!progress?.retry && ` · 重试 ${progress.retry}/${progress.max_retries}`}…
                  </div>
                )}
                {incompleteMessage && (
                  <Alert
                    type={interrupted || canceled ? "warning" : "error"}
                    title={incompleteMessage}
                    showIcon
                  />
                )}
                {!running && !isCompleteStatus(turn.status) && turn.preparation_usage && (
                  <div className="chat-turn-meta" role="status">
                    摘要准备已报告 {turn.preparation_usage.usage.total_tokens.toLocaleString()} tokens（共 {turn.preparation_usage.summary_calls} 次调用，按调用累计）
                    {turn.preparation_usage.unreported_calls > 0 && `；另有 ${turn.preparation_usage.unreported_calls} 次调用用量未知`}
                    ；未计入已完成轮次累计用量
                  </div>
                )}
                {turn.finish_reason === 'step_limit' && <div className="chat-paused" role="status"><span>达到本轮步数上限，执行进度已保存。</span>{onContinue && <button type="button" onClick={onContinue} disabled={streaming}>继续执行 →</button>}</div>}
                {!running && turn.blocks.some(b => b.type === 'text') && <div className="chat-response-actions"><CopyButton label="复制回答" text={turn.blocks.filter(b => b.type === 'text').map(b => b.text || '').join('\n\n')} /></div>}
                {isCompleteStatus(turn.status) && turn.usage && (
                  <div className="chat-turn-meta">
                    {turn.usage.total_tokens.toLocaleString()} tokens ·{" "}
                    {(turn.duration_ms / 1000).toFixed(1)} s · {turn.tool_calls}{" "}
                    次工具调用
                  </div>
                )}
              </div>
            </article>}
          </MessagePrimitive.Root>
  )
}
