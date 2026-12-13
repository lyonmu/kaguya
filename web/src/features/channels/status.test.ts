import { it } from 'node:test'
import assert from 'node:assert/strict'
import { finalChannelText } from './status'
import type { Block } from '../chat/types'

it('previews only the finished answer after weather lookup tools', () => {
  const progress: Block[] = [{ type: 'reasoning', text: 'private' }, { type: 'text', text: '查询中' }, { type: 'tool_call' }]
  const turn = { status: 'completed', finish_reason: 'stop', blocks: [...progress, ...progress, ...progress] } as const
  const answer = '上海天气\n\n完整预报'
  const blocks: Block[] = [...turn.blocks, { type: 'reasoning', text: 'private' }, { type: 'text', text: answer }, { type: 'text', text: ' ' }]
  assert.equal(finalChannelText({ ...turn, blocks }), answer)
  assert.equal(finalChannelText({ ...turn, blocks: progress }), '')
  assert.equal(finalChannelText({ ...turn, blocks, status: 'running' }), '')
  assert.equal(finalChannelText({ ...turn, blocks, status: 'interrupted' }), '')
  assert.equal(finalChannelText({ ...turn, blocks, finish_reason: 'step_limit' }), '')
})
