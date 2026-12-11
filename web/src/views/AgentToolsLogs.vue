<template>
  <div class="workspace-page">
    <div class="workspace-page-content log-page">
    <header class="workspace-page-heading">
      <h1 class="workspace-title">Agent Logs</h1>
      <div class="flex flex-wrap items-center gap-2">
        <RouterLink class="workspace-button" :to="{ name: 'ErrorLogs', query: { source: 'agent', level: 'all' } }">Tool events</RouterLink>
        <button
          @click="refreshLogs"
          :disabled="loading"
          class="workspace-button"
        >
          <svg v-if="loading" class="w-4 h-4 animate-spin mr-2" fill="none" viewBox="0 0 24 24">
            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
          </svg>
          <svg v-else class="w-4 h-4 mr-2" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"></path>
          </svg>
          Refresh
        </button>
        <button
          @click="exportLogs" title="Export the current page as CSV"
          :disabled="loading || logs.length === 0"
          class="workspace-button"
        >
          <svg class="w-4 h-4 mr-2" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 10v6m0 0l-3-3m3 3l3-3m2 8H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z"></path>
          </svg>
          Export CSV
        </button>
      </div>
    </header>

    <!-- Filters -->
    <div class="workspace-panel workspace-filters log-filters">
      <div class="grid grid-cols-2 md:grid-cols-4 lg:grid-cols-8 gap-4">
        <!-- Node Filter -->
        <div>
          <label for="agent-nodeId" class="block text-sm font-medium text-gray-700 mb-1">Node</label>
          <select id="agent-nodeId" v-model="filters.nodeId" @change="applyFilters" class="filter-select">
            <option value="all">All Nodes</option>
            <option v-for="node in availableNodes" :key="node.id" :value="node.id">
              {{ node.name || node.id }}
            </option>
          </select>
        </div>

        <!-- Project Filter -->
        <div>
          <label for="agent-project" class="block text-sm font-medium text-gray-700 mb-1">Project</label>
          <input
            id="agent-project" v-model="filters.project"
            @input="debouncedSearch"
            type="text"
            placeholder="Project or node…"
            class="filter-input w-full"
          >
        </div>

        <!-- Agent Filter -->
        <div>
          <label for="agent-agent" class="block text-sm font-medium text-gray-700 mb-1">Agent</label>
          <input
            id="agent-agent" v-model="filters.agent"
            @input="debouncedSearch"
            type="text"
            placeholder="Agent ID…"
            class="filter-input w-full"
          >
        </div>

        <!-- Time Range Filter -->
        <div>
          <label for="agent-timeRange" class="block text-sm font-medium text-gray-700 mb-1">Time Range</label>
          <select id="agent-timeRange" v-model="filters.timeRange" @change="handleTimeRangeChange" :disabled="!!filters.runId" class="filter-select">
            <option v-if="filters.runId" value="run">Entire run</option>
            <option value="1h">Last Hour</option>
            <option value="6h">Last 6 Hours</option>
            <option value="12h">Last 12 Hours</option>
            <option value="24h">Last 24 Hours</option>
            <option value="7d">Last 7 Days</option>
            <option value="30d">Last 30 Days</option>
            <option value="custom">Custom Range</option>
          </select>
        </div>

        <div>
          <label for="agent-status" class="block mb-1">Result</label>
          <select id="agent-status" v-model="filters.status" @change="applyFilters" class="filter-select">
            <option value="">All runs</option>
            <option value="completed">Completed</option>
            <option value="failed">Failed</option>
          </select>
        </div>

        <!-- Search -->
        <div class="lg:col-span-3 md:col-span-2">
          <label for="agent-keyword" class="block text-sm font-medium text-gray-700 mb-1">Search</label>
          <input 
            id="agent-keyword" v-model="filters.keyword"
            @input="debouncedSearch"
            type="text" 
            placeholder="Search payloads, errors, or trace"
            class="filter-input w-full"
          >
        </div>
      </div>

      <div v-if="filters.runId" class="mt-3 flex flex-wrap items-center gap-2 text-sm">
        <span>Run <strong class="break-all">{{ filters.runId }}</strong></span>
        <button type="button" class="workspace-button" @click="clearRunFilter">Clear run filter</button>
      </div>

      <!-- Custom Date Range -->
      <div v-if="filters.timeRange === 'custom'" class="mt-4 grid grid-cols-1 md:grid-cols-2 gap-4">
        <div>
          <label for="agent-startDate" class="block text-sm font-medium text-gray-700 mb-1">Start Date</label>
          <input 
            id="agent-startDate" v-model="filters.startDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
        <div>
          <label for="agent-endDate" class="block text-sm font-medium text-gray-700 mb-1">End Date</label>
          <input 
            id="agent-endDate" v-model="filters.endDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
      </div>
    </div>

    <!-- Content -->
    <div class="workspace-panel log-results" :aria-busy="loading">
      <div class="log-results-heading">
        <h2>Runs</h2>
        <span class="workspace-caption" role="status">{{ totalCount.toLocaleString() }} matching</span>
      </div>
      <div v-if="loading && !logs.length" class="flex items-center justify-center h-64">
        <div class="text-gray-500">Loading agent logs...</div>
      </div>
      
      <div v-else-if="error" class="p-4 bg-red-50 border border-red-200 text-red-700 text-sm">
        {{ error }}
      </div>
      
      <div v-else-if="!logs.length" class="workspace-empty">
        No retained runs match these filters
      </div>
      
      <div v-else class="log-list">
        <div class="log-column-headings" aria-hidden="true">
          <span>Agent</span><span>Project / node</span><span>Time</span><span>Result</span><span></span>
        </div>
        <div
          v-for="(log, index) in logs"
          :key="log._key"
          class="log-record"
        >
          <LogRecordButton :title="log._displayAgentId" :timestamp="log.timestamp" :time="log._formattedTimestamp"
                           :full-time="log.timestamp ? new Date(log.timestamp).toLocaleString() : ''"
                           :expanded="expandedLogs.has(log._key)" @toggle="toggleLogDetail(log._key)">
            <template #description>
              <span v-if="log.error" class="log-row-note" data-tone="error" :title="log.error">{{ log.error }}</span>
              <span v-else-if="log._summary" class="log-row-note">{{ log._summary }}</span>
            </template>
            <template #context>
              <span>{{ log._displayProjectId || '—' }}</span>
              <small v-if="log.node_id">{{ log.node_id }}</small>
            </template>
            <template #result>
              <span class="workspace-badge" :data-tone="log.error ? 'error' : log.delivery === 'suppressed' ? 'warning' : log._hasLlmOutput ? 'success' : undefined">
                {{ log.error ? 'Failed' : log.delivery === 'suppressed' ? 'Suppressed' : log._hasLlmOutput ? 'Completed' : 'No LLM output' }}
              </span>
            </template>
          </LogRecordButton>

          <div v-if="expandedLogs.has(log._key)" class="log-row-detail space-y-4 min-w-0">
            <dl class="log-metadata">
              <div v-for="field in log._metadata" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>{{ field.value }}</dd>
              </div>
            </dl>
            <RouterLink
              v-if="log.id && log._hasToolEvents"
              :to="{ name: 'ErrorLogs', query: { source: 'agent', level: 'all', run_id: log.id } }"
              class="workspace-button"
            >View tool events for this run</RouterLink>
            <LogPayload v-if="log.error" label="Run error" :value="log.error" />

            <details class="log-io-section">
              <summary>Input event</summary>
              <div>
                <p v-if="log._isRawInputTruncated" class="log-payload-note">The stored input snapshot was truncated.</p>
                <LogPayload v-if="log.raw_input" label="Raw input" :value="log.raw_input" />
                <p v-else class="log-payload-note">No input payload recorded.</p>
              </div>
            </details>

            <details class="log-io-section" open>
              <summary>Output</summary>
              <div class="space-y-3">
                <p v-if="log._isRawOutputTruncated" class="log-payload-note">The stored output snapshot was truncated.</p>
                <LogPayload v-if="log._hasLlmOutput" label="LLM result" :value="log._llmOutput" />
                <details v-if="log.raw_output && log._hasLlmOutput" class="log-io-section">
                  <summary>Full output event</summary>
                  <div><LogPayload label="Raw output" :value="log.raw_output" /></div>
                </details>
                <LogPayload v-else-if="log.raw_output" label="Raw output" :value="log.raw_output" />
                <p v-else class="log-payload-note">No output payload recorded.</p>
              </div>
            </details>

            <details class="log-io-section">
              <summary>Execution trace</summary>
              <div class="space-y-3">
                <AgentTraceViewer v-if="log.trace" :trace="log.trace" />
                <p v-else class="log-payload-note">No model or tool step recorded.</p>
              </div>
            </details>

            <!-- Comments -->
            <div class="mt-4 border-t border-gray-200 pt-5">
              <div class="flex items-baseline justify-between gap-2 mb-3">
                <h4 class="text-sm font-semibold text-gray-900">Comments</h4>
                <span v-if="log.comments && log.comments.length" class="text-xs text-gray-500 tabular-nums">
                  {{ log.comments.length }} total
                </span>
              </div>

              <div v-if="(log.comments && log.comments.length)" class="space-y-3 mb-4">
                <div
                  v-for="(c, ci) in log.comments"
                  :key="ci"
                  class="text-sm rounded-lg border border-gray-200 bg-white shadow-sm overflow-hidden"
                  :class="c.type === 'memory_summary' ? 'border-l-4 border-l-emerald-500' : 'border-l-4 border-l-blue-500'"
                >
                  <div class="px-3 py-2.5">
                    <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
                      <span class="font-medium text-gray-900">
                        {{ c.author || 'user' }}
                      </span>
                      <span class="text-xs text-gray-500 shrink-0">
                        {{ formatTimestamp(c.created_at) }}
                      </span>
                    </div>
                    <div class="flex flex-wrap gap-1.5 mb-2">
                      <span
                        v-if="c.type === 'memory_summary'"
                        class="inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium bg-emerald-50 text-emerald-800 ring-1 ring-emerald-100"
                      >
                        Memory Summary
                      </span>
                      <span
                        v-if="c.tag"
                        class="inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium bg-blue-50 text-blue-800 ring-1 ring-blue-100"
                      >
                        {{ c.tag }}
                      </span>
                      <span
                        v-if="c.status"
                        class="inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium bg-gray-50 text-gray-700 ring-1 ring-gray-200"
                      >
                        {{ c.status }}
                      </span>
                    </div>
                    <p class="text-gray-800 whitespace-pre-wrap break-words leading-relaxed text-[13px]">
                      {{ c.comment }}
                    </p>
                  </div>
                </div>
              </div>

              <!-- Composer (one-shot: comment + memory; locked after success) -->
              <div
                v-if="log._hasMemoryCommitted"
                class="rounded-xl border border-emerald-100 bg-emerald-50/60 px-4 py-3 text-sm text-emerald-900"
              >
                <div class="mb-2 flex flex-wrap items-center gap-2">
                  <span
                    class="inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium bg-emerald-100 text-emerald-900 ring-1 ring-emerald-200"
                  >
                    Feedback + Memory Done
                  </span>
                </div>
                Memory has been applied for this log from your feedback. Further comments are disabled.
              </div>
              <div v-else-if="log.id && log.agent_id" class="rounded-xl border border-gray-200 bg-gradient-to-b from-gray-50 to-white p-4 shadow-sm">
                <label :for="'agent-log-comment-' + index" class="block text-xs font-medium text-gray-600 mb-1.5">Feedback</label>
                <textarea
                  :id="'agent-log-comment-' + index"
                  v-model="getCommentDraft(log.id).text"
                  rows="3"
                  class="filter-input w-full resize-y min-h-[5rem] text-sm"
                  placeholder="Describe what to remember (false positive, prompt tweak, etc.). This will be saved and merged into agent memory."
                ></textarea>

                <div class="mt-3 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
                  <div class="w-full sm:max-w-xs">
                    <label :for="'agent-log-tag-' + index" class="block text-xs font-medium text-gray-600 mb-1.5">Tag</label>
                    <select :id="'agent-log-tag-' + index" v-model="getCommentDraft(log.id).tag" class="filter-select w-full text-sm">
                      <option value="fp">False Positive</option>
                      <option value="tp">True Positive</option>
                      <option value="improve_prompt">Improve Prompt</option>
                    </select>
                  </div>

                  <div class="flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:justify-end sm:pb-0.5 w-full sm:w-auto">
                    <button
                      type="button"
                      @click.stop="submitFeedbackAndMemory(log)"
                      :disabled="!getCommentDraft(log.id).text.trim() || submittingFeedback"
                      class="btn btn-primary btn-sm w-full sm:w-auto justify-center min-w-[10rem]"
                      title="Save your note and update agent memory in one step"
                    >
                      <span v-if="submittingFeedback">Working…</span>
                      <span v-else>Submit &amp; update memory</span>
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

    <!-- Pagination -->
    <div v-if="totalCount > 0" class="log-pagination">
      <div class="text-sm text-gray-700">
        Showing {{ ((currentPage - 1) * pageSize) + 1 }} to {{ Math.min(currentPage * pageSize, totalCount) }} of {{ totalCount }} logs
      </div>
      <div class="flex items-center space-x-2">
        <button 
          @click="previousPage" 
          :disabled="currentPage <= 1 || loading"
          class="workspace-button"
        >
          Previous
        </button>
        <span class="text-sm text-gray-700">
          Page {{ currentPage }} of {{ totalPages }}
        </span>
        <button 
          @click="nextPage" 
          :disabled="currentPage >= totalPages || loading"
          class="workspace-button"
        >
          Next
        </button>
      </div>
    </div>
  </div>
  </div>
  </div>
</template>

<script setup>
import LogRecordButton from '../components/LogRecordButton.vue'
import LogPayload from '../components/LogPayload.vue'
import { useRoute, useRouter } from 'vue-router'
import { downloadLogCSV } from '../utils/logs'
import { ref, shallowRef, reactive, onMounted, inject, computed, defineAsyncComponent, watch } from 'vue'
import { hubApi } from '@/api'
import { debounce } from '../utils/performance'
import { useDataCacheStore } from '../stores/dataCache'
const AgentTraceViewer = defineAsyncComponent(() => import('../components/AgentTraceViewer.vue'))

const $message = inject('$message')
const dataCache = useDataCacheStore()
const route = useRoute()
const router = useRouter()

const loading = ref(false)
const error = ref(null)
const logs = shallowRef([])
const totalCount = ref(0)

// Filters
const filters = reactive({
  nodeId: 'all',
  project: '',
  agent: '',
  runId: '',
  status: '',
  timeRange: '1h',
  startDate: '',
  endDate: '',
  keyword: ''
})

const availableNodes = ref([])

// Pagination
const currentPage = ref(1)
const pageSize = ref(50)
const expandedLogs = ref(new Set())
const commentDrafts = reactive({})
const submittingFeedback = ref(false)

function getCommentDraft(logId) {
  if (!logId) return { text: '', tag: 'fp' }
  if (!commentDrafts[logId]) {
    commentDrafts[logId] = { text: '', tag: 'fp' }
  }
  return commentDrafts[logId]
}

const totalPages = computed(() => {
  return Math.max(1, Math.ceil(totalCount.value / pageSize.value))
})

function getTimeRangeParams() {
  if (filters.runId) return {}
  if (filters.timeRange === 'custom') {
    const range = {}
    if (filters.startDate) range.start_time = new Date(filters.startDate).toISOString()
    if (filters.endDate) range.end_time = new Date(filters.endDate).toISOString()
    return range
  }

  const end = new Date()
  let start = new Date(end)

  switch (filters.timeRange) {
    case '1h':
      start.setHours(end.getHours() - 1)
      break
    case '6h':
      start.setHours(end.getHours() - 6)
      break
    case '12h':
      start.setHours(end.getHours() - 12)
      break
    case '24h':
      start.setDate(end.getDate() - 1)
      break
    case '7d':
      start.setDate(end.getDate() - 7)
      break
    case '30d':
      start.setDate(end.getDate() - 30)
      break
    default:
      start.setHours(end.getHours() - 1)
  }

  return {
    start_time: start.toISOString(),
    end_time: end.toISOString()
  }
}

function buildApiParams() {
  const params = {
    limit: pageSize.value,
    offset: (currentPage.value - 1) * pageSize.value
  }

  if (filters.nodeId && filters.nodeId !== 'all') {
    params.node_id = filters.nodeId
  }

  if (filters.keyword) {
    params.keyword = filters.keyword
  }

  if (filters.project) {
    params.project = filters.project
  }
  if (filters.agent) {
    params.agent = filters.agent
  }

  if (filters.status) params.status = filters.status
  if (filters.runId) params.id = filters.runId
  Object.assign(params, getTimeRangeParams())
  return params
}

let requestVersion = 0
const fetchLogs = async () => {
  const version = ++requestVersion
  loading.value = true
  error.value = null

  try {
    const params = buildApiParams()
    const response = await hubApi.getAgentLogs(params)

    if (version !== requestVersion) return
    logs.value = (response.logs || []).map(enrichAgentLog)
    totalCount.value = response.total_count || 0
    if (currentPage.value > totalPages.value) {
      currentPage.value = totalPages.value
      return fetchLogs()
    }
    if (filters.runId && logs.value.length) expandedLogs.value.add(logs.value[0]._key)
  } catch (err) {
    if (version !== requestVersion) return
    error.value = err.message
    $message?.error?.('Failed to fetch agent logs: ' + err.message)
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

const fetchAvailableNodes = async () => {
  try {
    const response = await hubApi.getErrorLogNodes()
    availableNodes.value = response.nodes.map(nodeId => ({
      id: nodeId,
      name: nodeId
    }))
  } catch (err) {
    console.warn('Failed to fetch error log nodes for agent tools logs:', err)
    try {
      const clusterInfo = await dataCache.fetchClusterInfo()
      const nodes = new Set()
      if (clusterInfo.self_id) nodes.add(clusterInfo.self_id)
      if (clusterInfo.nodes && Array.isArray(clusterInfo.nodes)) {
        clusterInfo.nodes.forEach(node => node.id && nodes.add(node.id))
      }
      availableNodes.value = Array.from(nodes).map(id => ({ id, name: id }))
    } catch {}
  }
}

const applyFilters = async () => {
  currentPage.value = 1
  expandedLogs.value.clear()
  await fetchLogs()
}

const debouncedSearch = debounce(() => {
  applyFilters()
}, 500)

const refreshLogs = async () => {
  await fetchLogs()
}

function toggleLogDetail(index) {
  if (expandedLogs.value.has(index)) {
    expandedLogs.value.delete(index)
  } else {
    expandedLogs.value.add(index)
  }
}

function previousPage() {
  if (currentPage.value > 1) {
    currentPage.value--
    fetchLogs()
  }
}

function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    fetchLogs()
  }
}

function formatTimestamp(ts) {
  if (!ts) return ''
  return new Date(ts).toLocaleString()
}

const TRUNCATED_AGENT_LOG_SUFFIX = /\.\.\. \(truncated, \d+ bytes total\)\s*$/

function stripAgentLogTruncationSuffix(text) {
  return String(text).replace(TRUNCATED_AGENT_LOG_SUFFIX, '')
}

function isTruncatedPayload(s) {
  if (s === null || s === undefined) return false
  return TRUNCATED_AGENT_LOG_SUFFIX.test(String(s))
}

function extractLlmOutput(raw, agentId) {
  if (!raw) return null
  try {
    const parsed = typeof raw === 'object' ? raw : JSON.parse(stripAgentLogTruncationSuffix(raw))
    const llm = parsed?.llm
    if (llm && typeof llm === 'object' && !Array.isArray(llm) && agentId) return llm[agentId] ?? null
    return llm ?? null
  } catch {
    return null
  }
}

function hasLogMemoryCommitted(log) {
  const list = log?.comments || []
  return list.some((c) => c.type === 'memory_summary' && c.status === 'committed')
}

function exportLogs() {
  downloadLogCSV('agent-logs',
    ['Timestamp', 'Node', 'Agent', 'Project', 'Project node sequence', 'Run ID', 'Duration ms', 'Delivery', 'Error', 'Raw input', 'Raw output', 'Trace'],
    logs.value.map(log => [log.timestamp, log.node_id, log.agent_id, log.project_id, log.project_node_sequence,
      log.id, log._durationMs, log.delivery, log.error, log.raw_input, log.raw_output, log.trace]))
}

async function submitFeedbackAndMemory(log) {
  const draft = getCommentDraft(log.id)
  const text = (draft.text || '').trim()
  if (!text || submittingFeedback.value) return
  submittingFeedback.value = true
  try {
    const resp = await hubApi.generateAgentMemoryFromLog(log.agent_id, log.id, {
      comment: text,
      tag: draft.tag
    })
    draft.text = ''
    draft.tag = 'fp'
    await fetchLogs()
    if (resp?.warning) {
      $message?.warning?.(resp.warning)
    } else {
      $message?.success?.('Feedback saved and memory updated')
    }
  } catch (err) {
    if (err?.status === 409) {
      await fetchLogs()
      $message?.warning?.(
        err.message ||
          'Agent memory was updated elsewhere. Logs refreshed — review and submit again if needed.'
      )
    } else {
      $message?.error?.('Failed to submit: ' + err.message)
    }
  } finally {
    submittingFeedback.value = false
  }
}

function enrichAgentLog(log, index) {
  const llmOutput = extractLlmOutput(log.raw_output, log.agent_id)
  const duration = log.duration_ms ?? llmOutput?.processing_time_ms
  const durationLabel = Number.isFinite(duration) ? duration.toLocaleString(undefined, { maximumFractionDigits: 2 }) + ' ms' : ''
  const committed = hasLogMemoryCommitted(log)
  return {
    ...log,
    _key: log.id ? log.agent_id + ':' + log.id : log.node_id + ':' + log.timestamp + ':' + index,
    _formattedTimestamp: formatTimestamp(log.timestamp),
    _displayAgentId: log.agent_id || 'Unknown agent',
    _displayProjectId: log.project_id || log.project_node_sequence,
    _summary: [durationLabel, log.is_test && 'Test run', committed && 'Memory committed'].filter(Boolean).join(' · '),
    _durationMs: duration,
    _hasToolEvents: log.duration_ms != null && /"type"\s*:\s*"tool"/.test(log.trace || ''),
    _isRawInputTruncated: isTruncatedPayload(log.raw_input),
    _llmOutput: llmOutput,
    _hasLlmOutput: llmOutput !== null,
    _isRawOutputTruncated: isTruncatedPayload(log.raw_output),
    _hasMemoryCommitted: committed,
    _metadata: [
      ['Run ID', log.id], ['Timestamp', formatTimestamp(log.timestamp)], ['Agent', log.agent_id],
      ['Project', log.project_id], ['Node', log.node_id], ['Project node sequence', log.project_node_sequence],
      ['Duration', durationLabel],
      ['Delivery', { pipeline: 'Pipeline output', suppressed: 'Suppressed by agent' }[log.delivery]]
    ].filter(([, value]) => value).map(([label, value]) => ({label, value}))
  }
}

function handleTimeRangeChange() {
  if (filters.timeRange !== 'custom') {
    filters.startDate = ''
    filters.endDate = ''
    applyFilters()
  }
}

function clearRunFilter() {
  router.replace({ query: { ...route.query, id: undefined } })
}

watch([() => route.query.agent, () => route.query.id], ([agent, id], previous) => {
  if (!previous.length || agent !== previous[0]) filters.agent = typeof agent === 'string' ? agent : ''
  filters.runId = typeof id === 'string' ? id : ''
  filters.timeRange = filters.runId ? 'run' : '1h'
  applyFilters()
}, { immediate: true })

onMounted(fetchAvailableNodes)
</script>

<style scoped>
.filter-select {
  background: var(--workspace-surface);
  @apply block w-full px-3 py-2 border border-slate-300 rounded-lg text-sm;
}

.filter-input {
  background: var(--workspace-surface);
  @apply block w-full px-3 py-2 border border-slate-300 rounded-lg text-sm;
}

.btn {
  @apply inline-flex items-center border font-medium rounded focus:outline-none focus:ring-2 focus:ring-offset-2 transition-colors;
}

.btn-secondary {
  @apply border-gray-300 text-gray-700 bg-white hover:bg-gray-50 focus:ring-blue-500;
}

.btn-primary {
  @apply border-transparent text-white bg-blue-600 hover:bg-blue-700 focus:ring-blue-500 disabled:opacity-50 disabled:cursor-not-allowed disabled:hover:bg-blue-600;
}

.btn-ghost {
  @apply border-gray-200 text-gray-600 bg-white hover:bg-gray-50 hover:text-gray-900 focus:ring-gray-400 disabled:opacity-50 disabled:cursor-not-allowed;
}

.btn-sm {
  @apply px-3 py-1.5 text-xs;
}

/* Trace panel: chevron reflects open state (Tailwind 3.3 has no group-open on <details>) */
.log-io-section {
  min-width: 0;
  border: 1px solid var(--workspace-line);
  border-radius: 8px;
}
.log-io-section summary {
  cursor: pointer;
  padding: 8px 12px;
  color: var(--workspace-ink);
  background: var(--workspace-subtle);
  font-size: .85rem;
  font-weight: 650;
}
.log-io-section > div { padding: 10px 12px; }
.log-payload-note { color: var(--workspace-muted); font-size: .8rem; }
</style>
