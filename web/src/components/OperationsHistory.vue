<template>
  <div class="workspace-page">
    <!-- Header -->
    <div class="workspace-page-content log-page">
    <header class="workspace-page-heading">
      <h1 class="workspace-title">Operations History</h1>
      <div class="flex items-center space-x-2">
        <button 
          @click="refreshHistory" 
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
          @click="exportOperations" title="Export the current page as CSV"
          :disabled="loading || operations.length === 0"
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
      <!-- (View mode toggle removed) -->

      <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-4">
        <!-- Operation Type Filter -->
        <div>
          <label for="ops-operationType" class="block text-sm font-medium text-gray-700 mb-1">Operation Type</label>
          <select id="ops-operationType" v-model="filters.operationType" @change="applyFilters" class="filter-select">
            <option value="">All Types</option>
            <option value="upgrade">HUB Upgrade</option>
            <option value="component_add">Component Add</option>
            <option value="component_update">Component Update</option>
            <option value="component_delete">Component Delete</option>
            <option value="change_push">Change Push</option>
            <option value="local_push">Local Push</option>
            <option value="project_start">Project Start</option>
            <option value="project_stop">Project Stop</option>
            <option value="project_restart">Project Restart</option>
            <option value="ruleset_hot_reload">Ruleset Hot Reload</option>
            <option value="agent_hot_reload">Agent Hot Reload</option>
            <option value="instruction_publish">Instruction Publish</option>
          </select>
        </div>

        <!-- Component Type Filter -->
        <div>
          <label for="ops-componentType" class="block text-sm font-medium text-gray-700 mb-1">Component Type</label>
          <select id="ops-componentType" v-model="filters.componentType" @change="applyFilters" class="filter-select">
            <option value="">All Components</option>
            <option value="hub">HUB</option>
            <option value="input">Input</option>
            <option value="output">Output</option>
            <option value="ruleset">Ruleset</option>
            <option value="plugin">Plugin</option>
            <option value="project">Project</option>
            <option value="agent">Agent</option>
            <option value="skill">Skill</option>
          </select>
        </div>

        <!-- Status Filter -->
        <div>
          <label for="ops-status" class="block text-sm font-medium text-gray-700 mb-1">Status</label>
          <select id="ops-status" v-model="filters.status" @change="applyFilters" class="filter-select">
            <option value="">All statuses</option>
            <option value="running">Running</option>
            <option value="success">Success</option>
            <option value="failed">Failed</option>
          </select>
        </div>

        <!-- Node Filter -->
        <div>
          <label for="ops-nodeId" class="block text-sm font-medium text-gray-700 mb-1">Node</label>
          <select id="ops-nodeId" v-model="filters.nodeId" @change="applyFilters" class="filter-select">
            <option value="all">All Nodes</option>
            <option v-for="nodeId in availableNodes" :key="nodeId" :value="nodeId">
              {{ nodeId }}
            </option>
          </select>
        </div>

        <!-- Time Range Filter -->
        <div>
          <label for="ops-timeRange" class="block text-sm font-medium text-gray-700 mb-1">Time Range</label>
          <select id="ops-timeRange" v-model="filters.timeRange" @change="handleTimeRangeChange" class="filter-select">
            <option value="1h">Last Hour</option>
            <option value="12h">Last 12 Hours</option>
            <option value="24h">Last 24 Hours</option>
            <option value="7d">Last 7 Days</option>
            <option value="30d">Last 30 Days</option>
            <option value="custom">Custom Range</option>
          </select>
        </div>

        <!-- Search -->
        <div>
          <label for="ops-keyword" class="block text-sm font-medium text-gray-700 mb-1">Search</label>
          <input 
            id="ops-keyword" v-model="filters.keyword"
            @input="debouncedSearch"
            type="text" 
            placeholder="Search operations…"
            class="filter-input"
          >
        </div>
      </div>

      <!-- Custom Date Range (shown when custom is selected) -->
      <div v-if="filters.timeRange === 'custom'" class="mt-4 grid grid-cols-1 md:grid-cols-2 gap-4">
        <div>
          <label for="ops-startDate" class="block text-sm font-medium text-gray-700 mb-1">Start Date</label>
          <input 
            id="ops-startDate" v-model="filters.startDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
        <div>
          <label for="ops-endDate" class="block text-sm font-medium text-gray-700 mb-1">End Date</label>
          <input 
            id="ops-endDate" v-model="filters.endDate"
            @change="applyFilters"
            type="datetime-local" 
            class="filter-input"
          >
        </div>
      </div>
      
      <!-- Node Statistics section removed per requirement -->
    </div>

    <!-- Content -->
    <div class="workspace-panel log-results" :aria-busy="loading">
      <div class="log-results-heading">
        <h2>Operations</h2>
        <span class="workspace-caption" role="status">{{ totalCount.toLocaleString() }} matching</span>
      </div>
      <div v-if="loading && !operations.length" class="flex items-center justify-center h-64">
        <div class="text-gray-500">Loading operations history...</div>
      </div>
      
      <div v-else-if="error" class="p-4 bg-red-50 border border-red-200 text-red-700 text-sm">
        {{ error }}
      </div>
      
      <div v-else-if="!operations.length" class="workspace-empty">
        No operations found
      </div>
      
      <div v-else class="log-list">
        <div class="log-column-headings" aria-hidden="true">
          <span>Operation</span><span>Target</span><span>Time</span><span>Status</span><span></span>
        </div>
        <div 
          v-for="operation in operations" 
          :key="getOperationKey(operation)" 
          class="log-record"
        >
          <LogRecordButton :title="getOperationTypeLabel(operation.type) || 'Unknown operation'"
                           :timestamp="operation.timestamp" :time="formatTimestamp(operation.timestamp)"
                           :full-time="formatFullTimestamp(operation.timestamp)"
                           :expanded="expandedOperations.has(getOperationKey(operation))"
                           @toggle="toggleOperationDetail(operation)">
            <template #context>
              <span v-if="operation.type === 'upgrade'">{{ operation.component_id }} · {{ operation.details?.message }}</span>
              <span v-else-if="operation.component_id">{{ operation.component_id }}</span>
              <span v-else>{{ operation.project_id || '—' }}</span>
              <small>{{ [operation.component_type, operation.details?.node_id || operation.node_id].filter(Boolean).join(' · ') }}</small>
            </template>
            <template #result>
              <span class="workspace-badge log-status" :data-tone="operation.status === 'success' ? 'success' : operation.status === 'failed' ? 'error' : undefined">
                {{ operation.status || 'Unknown' }}
              </span>
            </template>
          </LogRecordButton>

          <!-- Operation Details (expanded) -->
          <div v-if="expandedOperations.has(getOperationKey(operation))" class="log-row-detail space-y-3 min-w-0">
            <dl class="log-metadata">
              <div v-for="field in metadataFields(operation)" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>
                  <span v-if="field.tone" class="workspace-badge" :data-tone="field.tone">{{ field.value }}</span>
                  <template v-else>{{ field.value }}</template>
                </dd>
              </div>
            </dl>

            <section v-if="operation.type === 'upgrade'" class="ops-section">
              <div class="ops-section-heading">
                <strong>{{ operation.details?.message || 'Upgrade' }}</strong>
                <span class="ops-note">
                  Job {{ operation.details?.job_id || '—' }}<template v-if="operation.details?.executed_by"> · by {{ operation.details.executed_by }}</template>
                </span>
              </div>
              <ul v-if="operation.details?.nodes?.length" class="ops-nodes">
                <li v-for="node in operation.details.nodes" :key="node.id">
                  <span class="ops-nodes-id">{{ node.id }}</span>
                  <span class="ops-nodes-role">{{ node.leader ? 'Leader' : 'Follower' }}</span>
                  <span class="ops-nodes-version">{{ node.version || 'Unknown' }} → {{ operation.component_id }}</span>
                </li>
              </ul>
              <p v-else class="ops-note">No node list recorded for this job.</p>
            </section>

            <section v-if="operation.error" class="ops-error">
              <h4>Error</h4>
              <pre>{{ operation.error }}</pre>
            </section>

            <!-- Diff View (for change operations) -->
            <div v-if="operation.diff || (operation.old_content && operation.new_content)" class="mt-4">
              <h4 class="text-sm font-medium text-gray-900 mb-2">Changes</h4>
              <div class="bg-gray-100 rounded-md" style="height: 300px;">
                <MonacoEditor 
                  :key="`diff-${getOperationKey(operation)}`"
                  :value="operation.new_content || ''" 
                  :original-value="operation.old_content || ''"
                  :language="getLanguageForComponent(operation.component_type)" 
                  :read-only="true" 
                  :diff-mode="true"
                  style="height: 100%; width: 100%;"
                />
              </div>
            </div>

            <!-- Content View (for single content operations) -->
            <div v-else-if="operation.new_content" class="mt-4">
              <h4 class="text-sm font-medium text-gray-900 mb-2">Content</h4>
              <div class="bg-gray-100 rounded-md" style="height: 300px;">
                <MonacoEditor 
                  :key="`content-${getOperationKey(operation)}`"
                  :value="operation.new_content" 
                  :language="getLanguageForComponent(operation.component_type)" 
                  :read-only="true" 
                  :diff-mode="false"
                  style="height: 100%; width: 100%;"
                />
              </div>
            </div>
          </div>
        </div>
      </div>

    <!-- Pagination -->
    <div v-if="totalCount > 0" class="log-pagination">
      <div class="text-sm text-gray-700">
        Showing {{ ((currentPage - 1) * pageSize) + 1 }} to {{ Math.min(currentPage * pageSize, totalCount) }} of {{ totalCount }} operations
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
import { useRoute } from 'vue-router'
import LogRecordButton from './LogRecordButton.vue'
import { ref, computed, onMounted, nextTick, inject } from 'vue'
import { hubApi } from '../api'
import { useDataCacheStore } from '../stores/dataCache'
import MonacoEditor from './MonacoEditor.vue'
import { debounce } from '../utils/performance'

// State
const operations = ref([])
const loading = ref(false)
const error = ref(null)
const totalCount = ref(0)
const currentPage = ref(1)
const pageSize = ref(20)
const expandedOperations = ref(new Set())
// Node statistics no longer used (feature removed)
const nodeStats = ref({}) // kept empty for backward compatibility
const availableNodes = ref([])
const isClusterMode = computed(() => availableNodes.value.length > 1)

// Global message component
const $message = inject('$message', window?.$toast)

// Filters
const upgradeHistory = useRoute().query.operation_type === 'upgrade'
const filters = ref({
  operationType: upgradeHistory ? 'upgrade' : '',
  componentType: '',
  status: '',
  timeRange: upgradeHistory ? '30d' : '1h',
  startDate: '',
  endDate: '',
  keyword: '',
  nodeId: 'all'
})

// Computed properties
const totalPages = computed(() => Math.ceil(totalCount.value / pageSize.value))

// Lifecycle hooks
const dataCache = useDataCacheStore()
const clusterInfo = ref({})

async function loadClusterInfo() {
  try {
    clusterInfo.value = await dataCache.fetchClusterInfo()
  } catch (e) {
    clusterInfo.value = {}
  }
}

onMounted(() => {
  setDefaultTimeRange()
  loadClusterInfo().then(() => {
    fetchAvailableNodes().then(() => {
      fetchOperationsHistory()
    })
  })
})



// Methods
function toLocalISOString(date) {
  // Generate local timezone yyyy-MM-ddTHH:mm string
  const pad = n => n < 10 ? '0' + n : n
  return date.getFullYear() + '-' + pad(date.getMonth() + 1) + '-' + pad(date.getDate()) + 'T' + pad(date.getHours()) + ':' + pad(date.getMinutes())
}

function setDefaultTimeRange() {
  const now = new Date()
  const start = new Date(now.getTime() - (upgradeHistory ? 720 : 1) * 60 * 60 * 1000)
  
  filters.value.startDate = toLocalISOString(start)
  filters.value.endDate = toLocalISOString(now)
}

function handleTimeRangeChange() {
  if (filters.value.timeRange !== 'custom') {
    const now = new Date()
    let startTime
    
    switch (filters.value.timeRange) {
      case '1h':
        startTime = new Date(now.getTime() - 60 * 60 * 1000)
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
    
    filters.value.startDate = toLocalISOString(startTime)
    filters.value.endDate = toLocalISOString(now)
  }
  
  applyFilters()
}

async function fetchOperationsHistory() {
  loading.value = true
  error.value = null
  
  try {
    const params = {}
    
    if (filters.value.operationType) {
      params.operation_type = filters.value.operationType
    }
    if (filters.value.componentType) {
      params.component_type = filters.value.componentType
    }
    if (filters.value.status) {
      params.status = filters.value.status
    }
    if (filters.value.keyword) {
      params.keyword = filters.value.keyword
    }
    if (filters.value.nodeId && filters.value.nodeId !== 'all') {
      params.node_id = filters.value.nodeId
    }
    // Use local time string concatenated with ISO format, with local timezone
    if (filters.value.startDate) {
      const start = new Date(filters.value.startDate)
      params.start_time = start.toISOString()
    }
    if (filters.value.timeRange === 'custom' && filters.value.endDate) {
      const end = new Date(filters.value.endDate)
      params.end_time = end.toISOString()
    }
    
    params.limit = pageSize.value.toString()
    params.offset = ((currentPage.value - 1) * pageSize.value).toString()

    // Use unified operations history endpoint - works for both leader and follower nodes
    const response = await dataCache.fetchOperationsHistory(params)
    
    // Ensure each operation has node_id; default to self if missing
    const selfId = clusterInfo.value.self_id || 'unknown'
    const ops = (response.operations || []).map(op => {
      if (!op.node_id && !(op.details && op.details.node_id)) {
        if (!op.details) op.details = {}
        op.details.node_id = selfId
      }
      return op
    })
    operations.value = ops

    totalCount.value = response.total_count || ops.length
    
    // No longer extract nodes from operations - use cluster info instead
    // This prevents the dropdown from losing options when filtering
    
  } catch (e) {
    console.error('Error fetching operations history:', e)
    error.value = e.message || 'Failed to fetch operations history'
    operations.value = []
    totalCount.value = 0
  } finally {
    loading.value = false
  }
}

// New function to fetch available nodes from cluster info
async function fetchAvailableNodes() {
  try {
    const response = await hubApi.getOperationsHistoryNodes()
    
    // Convert to expected format (just array of node IDs)
    availableNodes.value = response.nodes || []
    
  } catch (err) {
    console.warn('Failed to fetch known nodes for operations history:', err)
    // Fallback: use cluster info (current online nodes only)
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
      
      // Convert to expected format (just array of node IDs)
      availableNodes.value = Array.from(nodes)
      
    } catch (err2) {
      console.warn('Failed to fetch cluster info as fallback:', err2)
      // Final fallback: if cluster info fails, ensure current node is available
      if (clusterInfo.value.self_id) {
        availableNodes.value = [clusterInfo.value.self_id]
      }
    }
  }
}

function refreshEditorsLayout() {
  // Give editors some time to render
  setTimeout(() => {
    const editorElements = document.querySelectorAll('.monaco-editor-container')
    editorElements.forEach(el => {
      const editor = el.__vue__?.exposed
      if (editor) {
        const monacoEditor = editor.getEditor()
        const diffEditor = editor.getDiffEditor()
        
        if (monacoEditor) {
          monacoEditor.layout()
        }
        
        if (diffEditor) {
          diffEditor.layout()
        }
      }
    })
  }, 300)
}

function applyFilters() {
  currentPage.value = 1
  fetchOperationsHistory()
}

// handleViewModeChange removed (no longer needed)

const debouncedSearch = debounce(() => {
  applyFilters()
}, 500)

function refreshHistory() {
  fetchAvailableNodes().then(() => {
    fetchOperationsHistory()
  })
}

function exportOperations() {
  try {
    // Create CSV headers
    const headers = ['Type', 'Component Type', 'Component ID', 'Project ID', 'Status', 'Timestamp', 'Error']
    
    // Convert operations to CSV format
    const csvData = operations.value.map(op => [
      getOperationTypeLabel(op.type),
      op.component_type || '',
      op.component_id || '',
      op.project_id || '',
      op.status,
      formatFullTimestamp(op.timestamp),
      op.error || ''
    ])
    
    // Add headers to data
    csvData.unshift(headers)
    
    // Convert to CSV string
    const csvString = csvData.map(row => 
      row.map(cell => 
        typeof cell === 'string' && cell.includes(',') ? `"${cell}"` : cell
      ).join(',')
    ).join('\n')
    
    // Create and download file
    const blob = new Blob([csvString], { type: 'text/csv;charset=utf-8;' })
    const link = document.createElement('a')
    
    if (link.download !== undefined) {
      const url = URL.createObjectURL(blob)
      link.setAttribute('href', url)
      link.setAttribute('download', `operations_history_${new Date().toISOString().split('T')[0]}.csv`)
      link.style.visibility = 'hidden'
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
      URL.revokeObjectURL(url)
    }
    
    $message?.success?.('Operations history exported successfully')
  } catch (e) {
    $message?.error?.('Failed to export operations history')
  }
}

function toggleOperationDetail(operation) {
  const key = getOperationKey(operation)
  if (expandedOperations.value.has(key)) {
    expandedOperations.value.delete(key)
  } else {
    expandedOperations.value.add(key)
  }
  
  // Refresh editor layout after expansion
  if (expandedOperations.value.has(key)) {
    nextTick(() => {
      refreshEditorsLayout()
    })
  }
}

function previousPage() {
  if (currentPage.value > 1) {
    currentPage.value--
    fetchOperationsHistory()
  }
}

function nextPage() {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    fetchOperationsHistory()
  }
}

// Helper functions
function getOperationTypeLabel(type) {
  const labels = {
    'upgrade': 'HUB Upgrade',
    'component_add': 'Component Add',
    'component_update': 'Component Update',
    'component_delete': 'Component Delete',
    'change_push': 'Change Push',
    'local_push': 'Local Push',
    'project_start': 'Project Start',
    'project_stop': 'Project Stop',
    'project_restart': 'Project Restart',
    'ruleset_hot_reload': 'Ruleset Hot Reload',
    'agent_hot_reload': 'Agent Hot Reload',
    'instruction_publish': 'Instruction Publish'
  }
  return labels[type] || type
}

// Detail fields render as a full-width auto-fitting grid so short values do not
// leave the panel half empty.
function metadataFields(operation) {
  const cluster = isClusterMode.value
  return [
    { label: 'Type', value: getOperationTypeLabel(operation.type) },
    { label: 'Component', value: operation.component_type },
    { label: 'Component ID', value: operation.component_id },
    { label: 'Project ID', value: operation.project_id },
    operation.type === 'upgrade' ? { label: 'Scope', value: operation.details?.scope } : null,
    { label: 'Status', value: operation.status || 'Unknown', tone: statusTone(operation.status) },
    { label: 'Timestamp', value: formatFullTimestamp(operation.timestamp) },
    cluster || operation.type === 'upgrade' ? { label: 'Node ID', value: operation.details?.node_id || operation.node_id } : null,
    cluster ? { label: 'Node Address', value: operation.details?.node_address } : null
  ].filter(field => field && field.value !== undefined && field.value !== null && field.value !== '')
}

function statusTone(status) {
  return status === 'success' ? 'success' : status === 'failed' ? 'error' : undefined
}

function getLanguageForComponent(componentType) {
  switch (componentType) {
    case 'ruleset':
      return 'xml'
    case 'plugin':
      return 'go'
    default:
      return 'yaml'
  }
}

function formatTimestamp(timestamp) {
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

function formatFullTimestamp(timestamp) {
  const date = new Date(timestamp)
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

function getOperationKey(operation) {
  // Create a unique key for each operation using timestamp and operation details
  return `${operation.timestamp}-${operation.type}-${operation.component_type || ''}-${operation.component_id || ''}-${operation.project_id || ''}`
}
</script>

<style scoped>
.log-page, .log-list, .ops-error, .ops-section { grid-template-columns: minmax(0, 1fr); }
.log-record, .log-filters { min-width: 0; }

.ops-section {
  display: grid;
  gap: 8px;
  padding: 12px 14px;
  border: 1px solid var(--workspace-line);
  border-radius: 10px;
  background: var(--workspace-surface);
  font-size: .82rem;
}

.ops-section-heading {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 6px 14px;
}

.ops-section-heading strong { font-weight: 660; overflow-wrap: anywhere; }
.ops-note { color: var(--workspace-muted); font-size: .76rem; overflow-wrap: anywhere; }

.ops-nodes { display: grid; }

.ops-nodes li {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) auto minmax(0, 1fr);
  align-items: baseline;
  gap: 8px 12px;
  padding: 7px 0;
  border-top: 1px solid var(--workspace-line);
  font-size: .8rem;
}

.ops-nodes li:first-child { border-top: 0; }
.ops-nodes-id { font-weight: 600; overflow-wrap: anywhere; }
.ops-nodes-role { color: var(--workspace-muted); font-size: .71rem; font-weight: 650; letter-spacing: .04em; text-transform: uppercase; }
.ops-nodes-version { color: var(--workspace-muted); font-variant-numeric: tabular-nums; overflow-wrap: anywhere; text-align: end; }

.ops-error {
  display: grid;
  gap: 6px;
  padding: 12px 14px;
  border: 1px solid #f0c9d6;
  border-radius: 10px;
  background: #fdf3f6;
}

.ops-error h4 { margin: 0; color: var(--workspace-danger); font-size: .8rem; font-weight: 660; }
.ops-error pre { margin: 0; color: var(--workspace-danger); font-size: .78rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere; }

@media (max-width: 560px) {
  .ops-nodes li { grid-template-columns: minmax(0, 1fr) auto; }
  .ops-nodes-version { grid-column: 1 / -1; text-align: start; }
}

.filter-select {
  @apply w-full px-3 py-2 border border-gray-300 rounded-md shadow-sm focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-blue-500 text-sm;
}

.filter-input {
  @apply w-full px-3 py-2 border border-gray-300 rounded-md shadow-sm focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-blue-500 text-sm;
}

.btn {
  @apply px-3 py-2 text-sm font-medium rounded-md focus:outline-none focus:ring-2 focus:ring-offset-2 transition-colors;
}

.btn-secondary {
  @apply bg-white border border-gray-300 text-gray-700 hover:bg-gray-50 focus:ring-gray-500;
}

.btn-sm {
  @apply px-2 py-1 text-xs;
}

.btn:disabled {
  @apply opacity-50 cursor-not-allowed;
}
</style>
