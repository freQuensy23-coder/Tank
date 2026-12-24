import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const root = resolve(import.meta.dirname, '../..');
await import(pathToFileURL(resolve(root, 'scripts/node-typescript-loader.mjs')).href);
const api = resolve(root, 'vendor/openma/packages/managed-agents-api/src');
const { toSessionEventResponse } = await import(pathToFileURL(resolve(api, 'mappers/session-events.ts')).href);

const at = (n) => `2026-12-23T10:00:${String(n).padStart(2, '0')}.123Z`;
const text = (value) => ({ type: 'text', text: value });
const hex = (seed, length) => seed.repeat(length).slice(0, length);
const native = (seed) => `call_${hex(seed, 32)}|fc_${hex(seed, 50)}`;
const usage = { inputTokens: 900, outputTokens: 40, cacheReadInputTokens: 512, cacheCreationInputTokens: 0 };
const url = { type: 'base64', mediaType: 'image/png', data: 'AAAA' };
const stop = { type: 'requires_action', eventIds: [native('b')] };

const views = [
  { type: 'user.message', id: 'in-1', content: [text('Question one'), { type: 'image', source: url }] },
  { type: 'session.status_running', id: 'run-1', executionId: 'in-1' },
  { type: 'span.model_request_start', id: 'span-1', sessionThreadId: 'sthr_primary' },
  { type: 'agent.thinking', id: 'think-1' },
  { type: 'agent.message', id: 'msg-1', content: [text('Looking.')], sessionThreadId: 'sthr_primary' },
  { type: 'agent.custom_tool_use', id: native('b'), executionId: 'in-1', name: 'get_event', input: { z: 1, a: { n: 1.5 } } },
  { type: 'agent.tool_use', id: native('c'), name: 'bash', input: { command: 'ls' }, evaluatedPermission: 'allow' },
  { type: 'agent.mcp_tool_use', id: 'mcp-1', name: 'find', mcpServerName: 'news', input: {} },
  { type: 'span.model_request_end', id: 'span-2', isError: false, modelRequestStartId: 'span-1', modelUsage: usage, finishReason: 'tool_calls' },
  { type: 'user.message', id: 'in-2', content: [text('Question two')] },
  { type: 'agent.tool_result', id: 'res-1', toolUseId: native('c'), content: [text('a.txt'), { type: 'image', source: url }], isError: false },
  { type: 'agent.mcp_tool_result', id: 'res-2', mcpToolUseId: 'mcp-1', content: [text('no server')], isError: true },
  { type: 'session.status_idle', id: 'idle-1', executionId: 'in-1', stopReason: stop },
  { type: 'user.custom_tool_result', id: 'res-3', customToolUseId: native('b'), content: [text('{"ok":true}')], isError: false },
  { type: 'session.status_running', id: 'run-2', executionId: 'res-3' },
  { type: 'span.model_request_start', id: 'span-3' },
  { type: 'agent.message', id: 'msg-2', content: [text('Answer one')] },
  { type: 'span.model_request_end', id: 'span-4', isError: false, modelRequestStartId: 'span-3', modelUsage: usage },
  { type: 'session.usage', id: 'usage-1', usage: { inputTokens: 900 } },
  { type: 'session.status_idle', id: 'idle-2', executionId: 'res-3', stopReason: { type: 'end_turn' } },
  { type: 'session.warning', id: 'warn-1', source: 'x', message: 'careful' },
  { type: 'session.error', id: 'err-1', executionId: 'in-2', error: { type: 'unknown_error', message: 'x', retryStatus: { type: 'retrying' } } },
  { type: 'session.status_rescheduled', id: 'resched-1', executionId: 'in-2' },
  { type: 'agent.thread_context_compacted', id: 'compact-1' },
  { type: 'user.interrupt', id: 'interrupt-1' },
  { type: 'user.tool_confirmation', id: 'confirm-1', toolUseId: native('c'), result: 'allow' },
  { type: 'session.thread_created', id: 'thread-1', agentName: 'helper', sessionThreadId: 'sthr_2' },
  { type: 'session.thread_status_running', id: 'thread-2', agentName: 'helper', sessionThreadId: 'sthr_2' },
  { type: 'agent.message', id: 'thread-3', content: [text('Of another thread')], sessionThreadId: 'sthr_2' },
  { type: 'session.thread_status_idle', id: 'thread-4', agentName: 'helper', sessionThreadId: 'sthr_2', stopReason: { type: 'end_turn' } },
  { type: 'session.thread_status_rescheduled', id: 'thread-5', agentName: 'helper', sessionThreadId: 'sthr_2' },
  { type: 'session.thread_status_terminated', id: 'thread-6', agentName: 'helper', sessionThreadId: 'sthr_2' },
  { type: 'session.updated', id: 'updated-1', title: 'x' },
  { type: 'span.outcome_evaluation_start', id: 'outcome-1', iteration: 1, outcomeId: 'o' },
  { type: 'span.outcome_evaluation_ongoing', id: 'outcome-2', iteration: 1, outcomeId: 'o' },
  { type: 'span.outcome_evaluation_end', id: 'outcome-3', explanation: 'x', iteration: 1, outcomeEvaluationStartId: 'outcome-1', outcomeId: 'o', result: 'satisfied', usage },
  { type: 'session.status_running', id: 'run-3', executionId: 'in-2' },
  { type: 'agent.message', id: 'msg-3', content: [text('Answer two')] },
  { type: 'user.tool_result', id: 'extra-1', toolUseId: native('d'), content: [text('x')] },
  { type: 'user.define_outcome', id: 'extra-2', description: 'x', rubric: { type: 'text', content: 'x' }, outcomeId: 'o', maxIterations: 1 },
  { type: 'system.message', id: 'extra-3', content: [text('x')] },
  { type: 'agent.thread_message_received', id: 'extra-4', content: [text('x')], fromSessionThreadId: 'sthr_2' },
  { type: 'agent.thread_message_sent', id: 'extra-5', content: [text('x')], toSessionThreadId: 'sthr_2' },
  { type: 'session.status_terminated', id: 'extra-6' },
  { type: 'session.deleted', id: 'extra-7' },
];

const source = readFileSync(resolve(api, 'contracts/session-events.ts'), 'utf8');
const known = [...source.matchAll(/type: z\.literal\("((?:user|system|session|agent|span)\.[a-z_]+)"\)/g)].map((m) => m[1]);
const used = new Set(views.map((view) => view.type));
const missing = known.filter((type) => !used.has(type));
if (missing.length > 0) throw new Error(`No example of ${missing.join(', ')}`);

const wire = views.map((view, index) => toSessionEventResponse({ processedAt: at(index), ...view }));
const target = process.argv[2] ?? resolve(root, 'internal/agent/sessionimport/testdata/events.json');
writeFileSync(target, JSON.stringify(wire, null, 1) + '\n');
