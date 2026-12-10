<template>
  <div class="workspace-page">
    <div class="workspace-page-content log-page">
    <header class="workspace-page-heading">
      <h1 class="workspace-title">Error Logs</h1>
      <div class="flex items-center space-x-2">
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
      <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4">
        <!-- Source Filter -->
        <div>
          <label for="errors-source" class="block text-sm font-medium text-gray-700 mb-1">Source</label>
          <select id="errors-source" v-model="filters.source" @change="handleSourceChange" class="filter-select">
            <option value="all">All Sources</option>
            <option value="hub">Hub</option>
            <option value="plugin">Plugin</option>
            <option value="agent">Agent Tools</option>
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
            placeholder="Search messages..."
            class="filter-input w-full"
          >
        </div>
      </div>

      <div v-if="filters.plugin" class="plugin-filter">
        <span>Plugin <strong>{{ filters.plugin }}</strong></span>
        <button type="button" aria-label="Clear plugin filter" @click="clearPluginFilter">×</button>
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
        <h2>Errors</h2>
        <span class="workspace-caption" role="status">{{ totalCount.toLocaleString() }} matching</span>
      </div>
      <div v-if="loading && !logs.length" class="flex items-center justify-center h-64">
        <div class="text-gray-500">Loading error logs...</div>
      </div>
      
      <div v-else-if="error" class="p-4 bg-red-50 border border-red-200 text-red-700 text-sm">
        {{ error }}
      </div>
      
      <div v-else-if="!logs.length" class="workspace-empty">
        No error logs found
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
          <LogRecordButton :title="log.message || 'Untitled error'" :timestamp="log.timestamp" :time="log._formattedTimestamp"
                           :full-time="log._formattedFullTimestamp" :expanded="expandedLogs.has(index)" @toggle="toggleLogDetail(index)">
            <template #description>
              <span v-if="log.error && log.error !== log.message" class="log-row-note" :title="log.error">{{ log.error }}</span>
            </template>
            <template #context>
              <span class="log-status">{{ log.source || 'Unknown source' }}</span>
              <small v-if="log.node_id">{{ log.node_id }}</small>
            </template>
            <template #result>
              <span class="workspace-badge" :data-tone="['ERROR', 'FATAL'].includes(String(log.level).toUpperCase()) ? 'error' : undefined">
                {{ log.level ? String(log.level).toUpperCase() : '—' }}
              </span>
            </template>
          </LogRecordButton>

          <!-- Log Details (expanded) -->
          <div v-if="expandedLogs.has(index)" class="log-row-detail">
            <!-- Error Details (if any) -->
            <div v-if="log.error" class="mb-4">
              <h4 class="text-sm font-medium text-red-900 mb-2">Error Details</h4>
              <div class="bg-red-50 border border-red-200 rounded-md p-3">
                <pre class="text-sm text-red-700 whitespace-pre-wrap break-words">{{ log.error }}</pre>
              </div>
            </div>

            <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
              <!-- Basic Info -->
              <div>
                <h4 class="text-sm font-medium text-gray-900 mb-2">Log Details</h4>
                <dl class="space-y-1 text-sm">
                  <div class="grid grid-cols-3 gap-1">
                    <dt class="text-gray-500">Source:</dt>
                    <dd class="col-span-2 text-gray-900">{{ log.source }}</dd>
                  </div>
                  <div class="grid grid-cols-3 gap-1">
                    <dt class="text-gray-500">Level:</dt>
                    <dd class="col-span-2">
                      <span class="px-2 py-1 text-xs font-medium rounded-full" :class="getLevelClass(log.level)">
                        {{ log.level }}
                      </span>
                    </dd>
                  </div>
                  <div v-if="log.node_id" class="grid grid-cols-3 gap-1">
                    <dt class="text-gray-500">Node:</dt>
                    <dd class="col-span-2 text-gray-900">{{ log.node_id }}</dd>
                  </div>
                  <div class="grid grid-cols-3 gap-1">
                    <dt class="text-gray-500">Timestamp:</dt>
                    <dd class="col-span-2 text-gray-900">{{ log._formattedFullTimestamp }}</dd>
                  </div>
                </dl>
              </div>

              <!-- Context (if any) -->
              <div v-if="log.context && log.context !== log.message">
                <h4 class="text-sm font-medium text-gray-900 mb-2">Context</h4>
                <div class="bg-gray-50 border border-gray-200 rounded-md p-3">
                  <pre class="text-sm text-gray-700 whitespace-pre-wrap break-all">{{ log.context }}</pre>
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
// Node statistics feature removed; keep placeholder for compatibility
const nodeStats = ref({})
const totalCount = ref(0)
const currentPage = ref(1)
const pageSize = ref(20)
const availableNodes = ref([])
const dataCache = useDataCacheStore()
const clusterInfo = ref({})
const expandedLogs = ref(new Set())

// Filters
const filters = reactive({
  source: 'all',
  nodeId: 'all',
  timeRange: '1h',
  keyword: '',
  plugin: '',
  statsDate: '',
  startDate: '',
  endDate: ''
})

// Computed properties
const isClusterMode = computed(() => {
  return availableNodes.value.length > 1
})

// Error Logs API returns only ERROR/FATAL by default (level=error); no frontend level filter needed.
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
  return {
    ...log,
    _formattedTimestamp: formatTimestamp(log.timestamp),
    _formattedFullTimestamp: formatFullTimestamp(log.timestamp)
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
    limit: pageSize.value,
    offset: (currentPage.value - 1) * pageSize.value
  }

  if (filters.source !== 'all') params.source = filters.source
  if (filters.nodeId !== 'all') params.node_id = filters.nodeId
  if (filters.keyword) params.keyword = filters.keyword
  if (filters.plugin) params.plugin = filters.plugin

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

// New function to fetch available nodes from cluster info
const fetchAvailableNodes = async () => {
  try {
    const response = await hubApi.getErrorLogNodes()
    
    // Convert to expected format
    availableNodes.value = response.nodes.map(nodeId => ({
      id: nodeId,
      name: nodeId
    }))
    
  } catch (err) {
    console.warn('Failed to fetch error log nodes:', err)
    // Fallback: use cluster info
    try {
      const clusterInfo = await dataCache.fetchClusterInfo()
      
      // Extract nodes from cluster info
      const nodes = new Set()
      
      // Add current node (leader or follower)
      if (clusterInfo.self_id) {
        nodes.add(clusterInfo.self_id)
      }
      
      // Add all other nodes from cluster status
      if (clusterInfo.nodes && Array.isArray(clusterInfo.nodes)) {
        clusterInfo.nodes.forEach(node => {
          if (node.id) {
            nodes.add(node.id)
          }
        })
      }
      
      // Convert to expected format
      availableNodes.value = Array.from(nodes).map(nodeId => ({
        id: nodeId,
        name: nodeId
      }))
      
    } catch (err2) {
      console.warn('Failed to fetch cluster info as fallback:', err2)
      // Final fallback: if cluster info fails, ensure current node is available
      if (clusterInfo.value.self_id) {
        availableNodes.value = [{ id: clusterInfo.value.self_id, name: clusterInfo.value.self_id }]
      }
    }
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
  if (source === route.query.source && plugin === route.query.plugin) {
    applyFilters()
    return
  }
  router.replace({ query: { ...route.query, source, plugin } })
}

function clearPluginFilter() {
  router.replace({ query: { ...route.query, plugin: undefined } })
}

const debouncedSearch = debounce(() => {
  applyFilters()
}, 500)

const refreshLogs = async () => {
  await fetchErrorLogs()
}

// Add function to refresh both logs and nodes
const refreshAll = async () => {
  await fetchAvailableNodes()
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
    fetchErrorLogs()
  }
}

function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    fetchErrorLogs()
  }
}

function getLevelClass(level) {
  const classes = {
    'ERROR': 'bg-red-100 text-red-800',
    'FATAL': 'bg-red-100 text-red-800'
  }
  return classes[String(level).toUpperCase()] || 'bg-gray-100 text-gray-800'
}

const exportLogs = () => {
  if (logs.value.length === 0) return

  const csvContent = [
    ['Timestamp', 'Source', 'Level', 'Node', 'Message', 'Error', 'Context'].join(','),
    ...logs.value.map(log => [
      log.timestamp,
      log.source,
      log.level,
      log.node_id || '',
      `"${log.message.replace(/"/g, '""')}"`,
      `"${(log.error || '').replace(/"/g, '""')}"`,
      `"${(log.context || '').replace(/"/g, '""')}"`
    ].join(','))
  ].join('\n')

  const blob = new Blob([csvContent], { type: 'text/csv;charset=utf-8;' })
  const link = document.createElement('a')
  const url = URL.createObjectURL(blob)
  link.setAttribute('href', url)
  link.setAttribute('download', `error-logs-${new Date().toISOString().slice(0, 19)}.csv`)
  link.style.visibility = 'hidden'
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

watch(
  [() => route.query.source, () => route.query.plugin, () => route.query.date],
  ([source, plugin, date], previous) => {
    if (!previous.length || source !== previous[0]) {
      filters.source = ['hub', 'plugin', 'agent'].includes(source) ? source : 'all'
    }
    filters.plugin = filters.source === 'plugin' && typeof plugin === 'string' ? plugin : ''
    if (!previous.length || date !== previous[2]) {
      filters.statsDate = typeof date === 'string' && (date === 'today' || /^\d{4}-\d{2}-\d{2}$/.test(date)) ? date : ''
      filters.timeRange = filters.statsDate ? 'stats-date' : '1h'
      setDefaultTimeRange()
    }
    applyFilters()
  },
  { immediate: true }
)

onMounted(async () => {
  try {
    clusterInfo.value = await dataCache.fetchClusterInfo()
  } catch {}
  await fetchAvailableNodes()
})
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
