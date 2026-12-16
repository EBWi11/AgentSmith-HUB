import assert from 'node:assert/strict'
import test from 'node:test'
import { formatUsage, summarizeUsage } from '../src/utils/agentUsage.js'

test('Agent usage handles legacy traces and incomplete reporting without double-counting cached input', () => {
  const usage = { total_tokens: 11, prompt_tokens: 8, completion_tokens: 3, prompt_tokens_details: { cached_tokens: 5 } }
  const step = { type: 'llm', usage }
  assert.equal(formatUsage(usage), '11 tokens · 8 in · 5 cached · 3 out')
  assert.equal(summarizeUsage([step, { type: 'tool' }, step]), '22 tokens · 16 in · 10 cached · 6 out')
  assert.equal(summarizeUsage([{ type: 'llm' }, { type: 'llm' }]), '')
  assert.equal(summarizeUsage([step, { type: 'llm' }]), '11 tokens · 8 in · 5 cached · 3 out · reported for 1/2 turns')
  assert.equal(summarizeUsage([step, { type: 'llm', usage: { total_tokens: 10 } }]), '21 tokens')
})
