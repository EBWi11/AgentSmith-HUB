<template>
  <div class="workspace-page">
    <div class="workspace-page-content log-page">
    <header class="workspace-page-heading">
      <h1 class="workspace-title">Error Logs</h1>
      <div class="flex flex-wrap items-center gap-2">
        <RouterLink class="workspace-button" :to="{ name: 'AgentToolsLogs' }">Agent runs</RouterLink>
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
      <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-4">
        <!-- Source Filter -->
        <div>
          <label for="errors-source" class="block text-sm font-medium text-gray-700 mb-1">Source</label>
          <select id="errors-source" v-model="filters.source" @change="handleSourceChange" class="filter-select">
            <option value="all">All Sources</option>
              <option value="other">All except Plugin</option>
            <option value="hub">Hub</option>
            <option value="plugin">Plugin</option>
            <option value="agent">Agent Tools</option>
          </select>
        </div>

        <div>
          <label for="errors-level" class="block mb-1">Severity</label>
          <select id="errors-level" v-model="filters.level" @change="applyFilters" class="filter-select">
            <option value="error">Errors</option>
            <option value="warn">Warnings and errors</option>
            <option value="all">All recorded levels</option>
          </select>
        </div>

        <!-- Node Filter -->
        <div>
          <label for="errors-nodeId" class="block text-sm font-medium text-gray-700 mb-1">Node</label>
          <select id="errors-nodeId" v-model="filters.nodeId" @change="applyFilters" class="filter-select">
            <option value="all">All Nodes</option>
            <option v-for="node in availableNodes" :key="node.id" :value="node.id">
              {{ node.name || node.id }}
            </option>
          </select>
        </div>



        <!-- Time Range Filter -->
        <div>
          <label for="errors-timeRange" class="block text-sm font-medium text-gray-700 mb-1">Time Range</label>
          <select id="errors-timeRange" v-model="filters.timeRange" @change="handleTimeRangeChange" class="filter-select">
            <option v-if="filters.runId" value="run">Entire run</option>
            <option v-if="filters.statsDate" value="stats-date">{{ filters.statsDate === 'today' ? 'Today' : filters.statsDate }}</option>
            <option value="1h">Last Hour</option>
            <option value="6h">Last 6 Hours</option>
            <option value="12h">Last 12 Hours</option>
            <option value="24h">Last 24 Hours</option>
            <option value="7d">Last 7 Days</option>
            <option value="30d">Last 30 Days</option>
            <option value="custom">Custom Range</option>
          </select>
        </div>

        <!-- Search (fill remaining columns) -->
        <div class="lg:col-span-2">
          <label for="errors-keyword" class="block text-sm font-medium text-gray-700 mb-1">Search</label>
          <input 
            id="errors-keyword" v-model="filters.keyword"
            @input="debouncedSearch"
            type="text" 
            placeholder="Message, component, or context"
            class="filter-input w-full"
          >
        </div>
      </div>

      <div v-if="filters.plugin" class="plugin-filter">
        <span>Plugin <strong>{{ filters.plugin }}</strong></span>
        <button type="button" aria-label="Clear plugin filter" @click="clearPluginFilter">×</button>
      </div>

      <div v-if="filters.runId" class="plugin-filter">
        <span>Run <strong>{{ filters.runId }}</strong></span>
        <button type="button" aria-label="Clear run filter" @click="clearRunFilter">×</button>
      </div>

      <div v-if="filters.project" class="plugin-filter">
        <span>Project <strong>{{ filters.project }}</strong></span>
        <button type="button" aria-label="Clear project filter" @click="clearProjectFilter">×</button>
      </div>

      <!-- Custom Date Range (shown when custom is selected) -->
      <div v-if="filters.timeRange === 'custom'" class="mt-4 grid grid-cols-1 md:grid-cols-2 gap-4">
        <div>
          <label for="errors-startDate" class="block text-sm font-medium text-gray-700 mb-1">Start Date</label>
          <input 
            id="errors-startDate" v-model="filters.startDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
        <div>
          <label for="errors-endDate" class="block text-sm font-medium text-gray-700 mb-1">End Date</label>
          <input 
            id="errors-endDate" v-model="filters.endDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
      </div>

      <!-- Node statistics section removed per requirement -->
    </div>

    <!-- Content -->
    <div class="workspace-panel log-results" :aria-busy="loading">
      <div class="log-results-heading">
        <h2>Log entries</h2>
        <span class="workspace-caption" role="status">{{ totalCount.toLocaleString() }} matching</span>
      </div>
      <div v-if="loading && !logs.length" class="flex items-center justify-center h-64">
        <div class="text-gray-500">Loading error logs...</div>
      </div>
      
      <div v-else-if="error" class="p-4 bg-red-50 border border-red-200 text-red-700 text-sm">
        {{ error }}
      </div>
      
      <div v-else-if="!logs.length" class="workspace-empty">
        No retained logs match these filters
      </div>
      
      <div v-else class="log-list">
        <div class="log-column-headings" aria-hidden="true">
          <span>Message</span><span>Source / node</span><span>Time</span><span>Severity</span><span></span>
        </div>
        <div
          v-for="(log, index) in logs"
          :key="`${log.node_id}-${log.source}-${log.timestamp}-${index}`"
          class="log-record"
        >
          <LogRecordButton :title="log.message || 'Untitled log entry'" :timestamp="log.timestamp" :time="log._formattedTimestamp"
                           :full-time="log._formattedFullTimestamp" :expanded="expandedLogs.has(index)" @toggle="toggleLogDetail(index)">
            <template #description>
              <span v-if="log.error && log.error !== log.message" class="log-row-note" :title="log.error">{{ log.error }}</span>
            </template>
            <template #context>
              <span class="log-status">{{ log._sourceLabel }}</span>
              <small v-if="log._identity">{{ log._identity }}</small>
              <small v-if="log.node_id">{{ log.node_id }}</small>
            </template>
            <template #result>
              <span class="workspace-badge" :data-tone="log._tone">
                {{ log.level ? String(log.level).toUpperCase() : '—' }}
              </span>
            </template>
          </LogRecordButton>

          <div v-if="expandedLogs.has(index)" class="log-row-detail space-y-4">
            <dl class="log-metadata">
              <div v-for="field in log._metadata" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>{{ field.value }}</dd>
              </div>
            </dl>
            <RouterLink
              v-if="log._runId && log._agent"
              :to="{ name: 'AgentToolsLogs', query: { agent: log._agent, id: log._runId } }"
              class="workspace-button"
            >View agent run</RouterLink>
            <LogPayload label="Message" :value="log.message || 'Untitled log entry'" />
            <LogPayload v-if="log.error && log.error !== log.message" label="Error" :value="log.error" />
            <LogPayload v-if="log._context" label="Context" :value="log._context" />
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
import { downloadLogCSV } from '../utils/logs'
import { ref, shallowRef, reactive, onMounted, inject, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { hubApi } from '@/api'
import { debounce } from '../utils/performance'
import { useDataCacheStore } from '../stores/dataCache'

// Inject global message service
const $message = inject('$message')
const route = useRoute()
const router = useRouter()

// Reactive state
const loading = ref(false)
const error = ref(null)
const logs = shallowRef([])
const totalCount = ref(0)
const currentPage = ref(1)
const pageSize = ref(20)
const availableNodes = ref([])
const dataCache = useDataCacheStore()
const expandedLogs = ref(new Set())

// Filters
const filters = reactive({
  source: 'all',
  level: 'error',
  runId: '',
  nodeId: 'all',
  timeRange: '1h',
  keyword: '',
  plugin: '',
  project: '',
  statsDate: '',
  startDate: '',
  endDate: ''
})

const totalPages = computed(() => Math.ceil(totalCount.value / pageSize.value))

// Helper functions
const formatTimestamp = (timestamp) => {
  const date = new Date(timestamp)
  const now = new Date()
  const diff = now - date
  
  if (diff < 60000) { // Less than 1 minute
    return 'just now'
  } else if (diff < 3600000) { // Less than 1 hour
    return `${Math.floor(diff / 60000)} minutes ago`
  } else if (diff < 86400000) { // Less than 1 day
    return `${Math.floor(diff / 3600000)} hours ago`
  } else {
    return date.toLocaleString('en-US', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false
    })
  }
}

const formatFullTimestamp = (timestamp) => {
  return new Date(timestamp).toLocaleString('en-US', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
    timeZoneName: 'short'
  })
}

function enrichErrorLog(log) {
  let details = log.details
  if (!details && log.context) {
    try { details = JSON.parse(log.context) } catch {}
  }
  const context = details && typeof details === 'object' && !Array.isArray(details)
    ? Object.fromEntries(Object.entries(details).filter(([key, value]) => key !== 'error' || value !== log.error))
    : null
  const plugin = log.source === 'plugin' ? details?.plugin || details?.name : details?.plugin
  const rule = details?.rule_id || details?.ruleID
  const level = String(log.level).toUpperCase()
  return {
    ...log,
    _formattedTimestamp: formatTimestamp(log.timestamp),
    _formattedFullTimestamp: formatFullTimestamp(log.timestamp),
    _sourceLabel: { hub: 'HUB', plugin: 'Plugin', agent: 'Agent tool' }[log.source] || 'Unknown source',
    _identity: [plugin || details?.tool || details?.agent, details?.ruleset, rule].filter(Boolean).join(' · '),
    _tone: /^(ERROR|FATAL)/.test(level) ? 'error' : /^WARN/.test(level) ? 'warning' : undefined,
    _agent: details?.agent,
    _runId: details?.run_id,
    _context: context ? (Object.keys(context).length ? context : null) : log.context,
    _metadata: [
      ['Timestamp', formatFullTimestamp(log.timestamp)],
      ['Node', log.node_address || log.node_id],
      ['Location', log.file && (log.line ? log.file + ':' + log.line : log.file)],
      ['Line', !log.file && log.line ? log.line : null],
      ['Function', log.function],
      ['Plugin', plugin],
      ['Agent', details?.agent],
      ['Tool', details?.tool],
      ['Duration', details?.duration_ms != null ? details.duration_ms + ' ms' : null],
      ['Project', details?.project_id ?? details?.project],
      ['Project node sequence', details?.project_node_sequence],
      ['Ruleset', details?.ruleset],
      ['Rule', rule]
    ].filter(([, value]) => value).map(([label, value]) => ({label, value}))
  }
}

function toLocalISOString(date) {
  // 生成本地时区的 yyyy-MM-ddTHH:mm 字符串
  const pad = n => n < 10 ? '0' + n : n
  return date.getFullYear() + '-' + pad(date.getMonth() + 1) + '-' + pad(date.getDate()) + 'T' + pad(date.getHours()) + ':' + pad(date.getMinutes())
}

function setDefaultTimeRange() {
  const now = new Date()
  const oneHourAgo = new Date(now.getTime() - 60 * 60 * 1000)
  
  filters.startDate = toLocalISOString(oneHourAgo)
  filters.endDate = toLocalISOString(now)
}

function getRelativeRangeDates() {
  const now = new Date()
  let startTime

  switch (filters.timeRange) {
    case '1h':
      startTime = new Date(now.getTime() - 60 * 60 * 1000)
      break
    case '6h':
      startTime = new Date(now.getTime() - 6 * 60 * 60 * 1000)
      break
    case '12h':
      startTime = new Date(now.getTime() - 12 * 60 * 60 * 1000)
      break
    case '24h':
      startTime = new Date(now.getTime() - 24 * 60 * 60 * 1000)
      break
    case '7d':
      startTime = new Date(now.getTime() - 7 * 24 * 60 * 60 * 1000)
      break
    case '30d':
      startTime = new Date(now.getTime() - 30 * 24 * 60 * 60 * 1000)
      break
    default:
      startTime = new Date(now.getTime() - 60 * 60 * 1000)
  }

  return { startTime, endTime: now }
}

function handleTimeRangeChange() {
  if (filters.timeRange !== 'custom' && filters.timeRange !== 'stats-date') {
    const { startTime, endTime } = getRelativeRangeDates()
    filters.startDate = toLocalISOString(startTime)
    filters.endDate = toLocalISOString(endTime)
  }
  
  applyFilters()
}

const getTimeRangeParams = () => {
  const params = {}

  if (filters.timeRange === 'stats-date') return { date: filters.statsDate }
  if (filters.timeRange === 'run') return params

  // For preset ranges, always calculate relative to "now" at request time.
  // This prevents stale windows after long page sessions or manual refreshes.
  if (filters.timeRange !== 'custom') {
    const { startTime, endTime } = getRelativeRangeDates()
    params.start_time = startTime.toISOString()
    params.end_time = endTime.toISOString()
    return params
  }

  // For custom range, use user-selected absolute timestamps.
  if (filters.startDate) {
    params.start_time = new Date(filters.startDate).toISOString()
  }
  if (filters.endDate) {
    params.end_time = new Date(filters.endDate).toISOString()
  }
  
  return params
}

const buildApiParams = () => {
  const params = {
    level: filters.level,
    limit: pageSize.value,
    offset: (currentPage.value - 1) * pageSize.value
  }

  if (filters.source !== 'all') params.source = filters.source
  if (filters.nodeId !== 'all') params.node_id = filters.nodeId
  if (filters.keyword) params.keyword = filters.keyword
  if (filters.plugin) params.plugin = filters.plugin
  if (filters.project) params.project = filters.project
  if (filters.runId) params.run_id = filters.runId

  Object.assign(params, getTimeRangeParams())

  return params
}

let requestVersion = 0
const fetchErrorLogs = async () => {
  const version = ++requestVersion
  loading.value = true
  error.value = null

  try {
    const params = buildApiParams()
    
    // Use unified error logs endpoint - always call /error-logs
    // The backend will handle cluster aggregation automatically
    const response = await hubApi.getErrorLogs(params)
    if (version !== requestVersion) return
    
    logs.value = (response.logs || []).map(enrichErrorLog)
    totalCount.value = response.total_count || 0
    if (currentPage.value > Math.max(1, totalPages.value)) {
      currentPage.value = Math.max(1, totalPages.value)
      return fetchErrorLogs()
    }
    
    // No longer extract nodes from logs - use cluster info instead
    // This prevents the dropdown from losing options when filtering

  } catch (err) {
    if (version !== requestVersion) return
    error.value = err.message
    
    // Check if this is a follower node access error
    if (err.message.includes('only available on the leader node')) {
      error.value = 'Error logs are only available on the leader node. Please access the leader node to view error logs from all cluster nodes.'
    }
    
    $message?.error?.('Failed to fetch error logs: ' + err.message)
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

async function fetchAvailableNodes() {
  try {
    const { nodes } = await hubApi.getErrorLogNodes()
    availableNodes.value = nodes.map(id => ({ id, name: id }))
  } catch {
    try {
      const cluster = await dataCache.fetchClusterInfo()
      const ids = new Set([cluster.self_id, ...(cluster.nodes || []).map(node => node.id)])
      availableNodes.value = [...ids].filter(Boolean).map(id => ({ id, name: id }))
    } catch {}
  }
}

const applyFilters = async () => {
  currentPage.value = 1
  expandedLogs.value.clear()
  await fetchErrorLogs()
}

function handleSourceChange() {
  const source = filters.source === 'all' ? undefined : filters.source
  const plugin = source === 'plugin' ? route.query.plugin : undefined
  const run_id = source === 'agent' ? route.query.run_id : undefined
  if (source === route.query.source && plugin === route.query.plugin && run_id === route.query.run_id) {
    applyFilters()
    return
  }
  router.replace({ query: { ...route.query, source, plugin, run_id } })
}

function clearPluginFilter() {
  router.replace({ query: { ...route.query, plugin: undefined } })
}

function clearRunFilter() {
  router.replace({ query: { ...route.query, run_id: undefined } })
}

function clearProjectFilter() {
  router.replace({ query: { ...route.query, project: undefined } })
}

const debouncedSearch = debounce(() => {
  applyFilters()
}, 500)

const refreshLogs = async () => {
  expandedLogs.value.clear()
  await fetchErrorLogs()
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
    refreshLogs()
  }
}

function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    refreshLogs()
  }
}

const exportLogs = () => {
  downloadLogCSV('error-logs',
    ['Timestamp', 'Source', 'Level', 'Node', 'Message', 'Error', 'File', 'Line', 'Function', 'Context'],
    logs.value.map(log => [log.timestamp, log.source, log.level, log.node_id, log.message,
      log.error, log.file, log.line, log.function, log.details ?? log.context]))
}

watch(
  [() => route.query.source, () => route.query.plugin, () => route.query.date, () => route.query.run_id, () => route.query.level, () => route.query.project],
  ([source, plugin, date, runId, level, project], previous) => {
    if (!previous.length || source !== previous[0]) {
      filters.source = ['hub', 'plugin', 'agent', 'other'].includes(source) ? source : 'all'
    }
    filters.plugin = filters.source === 'plugin' && typeof plugin === 'string' ? plugin : ''
    filters.project = typeof project === 'string' ? project : ''
    filters.runId = filters.source === 'agent' && typeof runId === 'string' ? runId : ''
    if (!previous.length || level !== previous[4]) {
      filters.level = ['warn', 'all'].includes(level) ? level : 'error'
    }
    if (!previous.length || date !== previous[2] || runId !== previous[3]) {
      filters.statsDate = typeof date === 'string' && (date === 'today' || /^\d{4}-\d{2}-\d{2}$/.test(date)) ? date : ''
      filters.timeRange = filters.runId ? 'run' : filters.statsDate ? 'stats-date' : '1h'
      setDefaultTimeRange()
    }
    applyFilters()
  },
  { immediate: true }
)

onMounted(fetchAvailableNodes)
</script>

<style scoped>
.plugin-filter {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
  padding: 2px 5px 2px 9px;
  border: 1px solid var(--workspace-line);
  border-radius: 6px;
  color: var(--workspace-muted);
  background: var(--workspace-subtle);
  font-size: .78rem;
  overflow-wrap: anywhere;
}

.plugin-filter strong { color: var(--workspace-ink); font-weight: 650; }

.plugin-filter button {
  display: grid;
  width: 24px;
  min-height: 24px;
  place-items: center;
  border-radius: 4px;
  font-size: 1rem;
}

.plugin-filter button:hover { background: var(--workspace-line); }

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

.btn-sm {
  @apply px-2 py-1 text-xs;
}
</style>
