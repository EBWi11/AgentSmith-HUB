<template>
  <div class="dashboard">
    <div class="dashboard-content">
      <header class="overview-header">
        <h1 class="workspace-title">Overview</h1>
        <div class="overview-actions">
          <UpgradeStatus />
          <span class="updated-text" role="status">
            {{ refreshing ? 'Refreshing…' : lastUpdated ? `Updated ${lastUpdated}` : 'Waiting for data' }}
          </span>
          <button class="workspace-button" type="button" :disabled="refreshing" @click="refreshDashboard">
            Refresh
          </button>
        </div>
      </header>

      <p v-if="refreshFailed" class="refresh-warning" role="alert">
        {{ lastUpdated ? 'Refresh failed. Showing the last available data.' : 'Dashboard data is unavailable. Try refreshing.' }}
      </p>
      <p v-else-if="trafficRefreshFailed" class="refresh-warning" role="alert">
        {{ hasMessageData ? 'Traffic refresh failed. Showing the last available totals.' : 'Traffic totals are unavailable.' }}
      </p>

      <section class="traffic-panel" aria-labelledby="traffic-heading">
        <div class="traffic-header">
          <h2 id="traffic-heading">Pipeline activity</h2>
          <span>Today · all nodes</span>
        </div>
        <dl class="traffic-metrics">
          <div>
            <dt>Events in</dt>
            <dd :title="hasMessageData ? hubTotalStats.input.toLocaleString() : undefined">
              {{ hasMessageData ? formatMessagesPerDay(hubTotalStats.input) : '—' }}
            </dd>
          </div>
          <div>
            <dt>Events out</dt>
            <dd :title="hasMessageData ? hubTotalStats.output.toLocaleString() : undefined">
              {{ hasMessageData ? formatMessagesPerDay(hubTotalStats.output) : '—' }}
            </dd>
          </div>
          <div>
            <dt title="Project status on this node">Running projects</dt>
            <dd>
              {{ projectsLoaded ? projectStats.running : '—' }}
              <span v-if="projectsLoaded">/ {{ projectStats.total }}</span>
            </dd>
          </div>
          <div :class="{ 'traffic-warning': pluginStats.totalFailure > 0 }">
            <dt>Plugin failures</dt>
            <dd :title="lastUpdated ? pluginStats.totalFailure.toLocaleString() : undefined">
              <RouterLink
                v-if="lastUpdated && pluginStats.totalFailure > 0"
                class="metric-link"
                :to="pluginErrorLogs()"
                :aria-label="`${pluginStats.totalFailure.toLocaleString()} plugin failures. View error logs.`"
              >{{ formatNumber(pluginStats.totalFailure) }}</RouterLink>
              <template v-else>{{ lastUpdated ? '0' : '—' }}</template>
            </dd>
          </div>
          <div :class="{ 'traffic-warning': failureSummary?.other_failures > 0 }">
            <dt title="Recorded errors from HUB and Agent tools">Other failures</dt>
            <dd :title="failureSummary?.other_failures.toLocaleString()">
              <RouterLink
                v-if="failureSummary"
                class="metric-link"
                :to="failureLogs({ source: 'other' })"
                :aria-label="`${failureSummary.other_failures.toLocaleString()} other failures. View error logs.`"
              >{{ formatNumber(failureSummary.other_failures) }}</RouterLink>
              <template v-else>—</template>
            </dd>
          </div>
        </dl>
      </section>

      <div class="dashboard-grid">
        <section class="workspace-panel" aria-labelledby="projects-heading" :aria-busy="loading.projects">
          <div class="panel-heading">
            <h2 id="projects-heading">Projects</h2>
            <span v-if="projectStats.error" class="status-badge" data-status="error">
              {{ projectStats.error }} in error
            </span>
            <span v-else-if="projectsLoaded">{{ projectStats.total }} total</span>
          </div>

          <table v-if="projectRows.length" class="workspace-table project-table">
            <colgroup>
              <col class="project-column">
              <col class="status-column">
              <col span="3">
              <col class="components-column">
            </colgroup>
            <thead>
              <tr>
                <th scope="col">Project</th>
                <th scope="col" class="project-status-cell">Status</th>
                <th scope="col" class="numeric">In today</th>
                <th scope="col" class="numeric">Out today</th>
                <th scope="col" class="numeric" title="Recorded project errors today">Failed</th>
                <th scope="col" class="numeric project-components-cell">Components</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="{ project, traffic, failures } in projectRows" :key="project.id">
                <th scope="row">
                  <RouterLink class="row-link" :title="project.id" :to="{ name: 'ProjectDetail', params: { id: project.id } }">
                    {{ project.id }}
                  </RouterLink>
                  <span class="mobile-project-status">
                    <span class="status-badge" :data-status="project.status">{{ project.status || 'Unknown' }}</span>
                    <span v-if="project.mismatch" class="status-note">Node mismatch</span>
                  </span>
                </th>
                <td class="project-status-cell">
                  <span class="status-badge" :data-status="project.status">{{ project.status || 'Unknown' }}</span>
                  <span v-if="project.mismatch" class="status-note">Node mismatch</span>
                </td>
                <td class="numeric" :title="hasMessageData ? traffic.input.toLocaleString() : undefined">
                  {{ hasMessageData ? formatMessagesPerDay(traffic.input) : '—' }}
                </td>
                <td class="numeric" :title="hasMessageData ? traffic.output.toLocaleString() : undefined">
                  {{ hasMessageData ? formatMessagesPerDay(traffic.output) : '—' }}
                </td>
                <td class="numeric">
                  <RouterLink
                    v-if="failures > 0"
                    class="failed-value"
                    :to="failureLogs({ project: project.id })"
                    :aria-label="`${failures.toLocaleString()} failures for ${project.id}. View error logs.`"
                    :title="failures.toLocaleString()"
                  >{{ formatNumber(failures) }}</RouterLink>
                  <span v-else>{{ failures ?? '—' }}</span>
                </td>
                <td class="numeric project-components-cell">{{ project.components ?? '—' }}</td>
              </tr>
            </tbody>
          </table>
          <p v-else class="dashboard-empty">
            {{ loading.projects ? 'Loading projects…' : projectsLoaded ? 'No projects yet.' : 'Projects unavailable.' }}
          </p>
          <div v-if="projectStats.total > overviewRowLimit" class="panel-footer">
            <button class="text-action" type="button" :aria-expanded="showAllProjects" @click="showAllProjects = !showAllProjects">
              {{ showAllProjects ? 'Show fewer projects' : `Show all ${projectStats.total} projects` }}
            </button>
          </div>
        </section>

        <div class="operations-column">
          <section class="workspace-panel" aria-labelledby="cluster-heading" :aria-busy="loading.cluster">
            <div class="panel-heading">
              <h2 id="cluster-heading">Cluster</h2>
              <RouterLink class="text-action" :to="{ name: 'Cluster' }">View nodes</RouterLink>
            </div>
            <dl class="cluster-metrics">
              <div>
                <dt>Active nodes</dt>
                <dd>
                  {{ clusterNodes.length ? clusterStats.active : '—' }}
                  <span v-if="clusterNodes.length">/ {{ clusterStats.total }}</span>
                </dd>
              </div>
              <div>
                <dt>{{ localMetricsOnly ? 'Local CPU' : 'Avg CPU' }}</dt>
                <dd>{{ hasSystemData ? `${formatPercent(systemStats.avgCPU)}%` : '—' }}</dd>
              </div>
              <div>
                <dt>{{ localMetricsOnly ? 'Local memory' : 'Avg memory' }}</dt>
                <dd>{{ hasSystemData ? `${formatPercent(systemStats.avgMemory)}%` : '—' }}</dd>
              </div>
            </dl>
            <ClusterNodeList v-if="clusterNodes.length" :nodes="clusterNodes" :leader-version="leaderVersion" />
            <p v-else class="dashboard-empty">{{ loading.cluster ? 'Loading nodes…' : 'No cluster nodes available.' }}</p>
          </section>

          <section class="workspace-panel" aria-labelledby="changes-heading" :aria-busy="loading.changes">
            <div class="panel-heading">
              <h2 id="changes-heading">Configuration</h2>
            </div>
            <RouterLink
              v-for="change in configurationLinks"
              :key="change.route"
              class="configuration-link"
              :to="{ name: change.route }"
            >
              <span>{{ change.label }}</span>
              <span class="change-count" :class="{ 'change-count-pending': change.count > 0 }">
                {{ changesLoaded ? change.count : '—' }}
              </span>
              <span class="row-chevron" aria-hidden="true"></span>
            </RouterLink>
          </section>
        </div>
      </div>

      <ProjectTopologyPanel
        :projects="orderedProjects"
        :project-traffic="projectTraffic"
        :loading="loading.projects"
        :loaded="projectsLoaded"
      />

      <div class="dashboard-grid workloads-grid" :class="{ 'workloads-grid-single': !llmAvailable }">
        <section class="workspace-panel" aria-labelledby="plugins-heading" :aria-busy="loading.stats">
          <div class="panel-heading">
            <h2 id="plugins-heading">Plugin calls</h2>
            <RouterLink class="text-action" :to="pluginErrorLogs()">Error logs</RouterLink>
          </div>
          <p v-if="lastUpdated" class="workload-summary">
            {{ pluginRows.length }} used today · {{ formatNumber(pluginStats.totalSuccess) }} successful
          </p>
          <table v-if="pluginRows.length" class="workspace-table plugin-table">
            <thead>
              <tr>
                <th scope="col">Plugin</th>
                <th scope="col" class="numeric">Calls</th>
                <th scope="col" class="numeric">Failed</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="plugin in visiblePlugins" :key="plugin.name">
                <th scope="row">
                  <RouterLink class="row-link" :title="plugin.name" :to="{ name: 'PluginDetail', params: { id: plugin.name } }">
                    {{ plugin.name }}
                  </RouterLink>
                </th>
                <td class="numeric" :title="plugin.total.toLocaleString()">{{ formatNumber(plugin.total) }}</td>
                <td class="numeric">
                  <RouterLink
                    v-if="plugin.failure > 0"
                    class="failed-value"
                    :to="pluginErrorLogs(plugin.name)"
                    :aria-label="`${plugin.failure.toLocaleString()} failures for ${plugin.name}. View error logs.`"
                    :title="plugin.failure.toLocaleString()"
                  >{{ formatNumber(plugin.failure) }}</RouterLink>
                  <span v-else>0</span>
                </td>
              </tr>
            </tbody>
          </table>
          <p v-else class="dashboard-empty">
            {{ loading.stats ? 'Loading plugin calls…' : lastUpdated ? 'No plugin calls today.' : 'Plugin statistics unavailable.' }}
          </p>
          <div v-if="pluginRows.length > overviewRowLimit" class="panel-footer">
            <button class="text-action" type="button" :aria-expanded="showAllPlugins" @click="showAllPlugins = !showAllPlugins">
              {{ showAllPlugins ? 'Show fewer plugins' : `Show all ${pluginRows.length} plugins` }}
            </button>
          </div>
        </section>

        <section v-if="llmAvailable" class="workspace-panel" aria-labelledby="agents-heading" :aria-busy="loading.stats">
          <div class="panel-heading">
            <h2 id="agents-heading">Agents</h2>
            <RouterLink class="text-action" :to="{ name: 'AgentToolsLogs' }">Agent logs</RouterLink>
          </div>
          <p v-if="agentList.length" class="workload-summary">
            {{ agentStats.running }}/{{ agentStats.total }} running · {{ formatNumber(agentStats.dailyCallTotal) }} calls today
            <template v-if="agentStats.dailyAvgLatencyMs != null"> · {{ formatLatencyMs(agentStats.dailyAvgLatencyMs) }} avg</template>
          </p>
          <table v-if="agentList.length" class="workspace-table agent-table">
            <thead>
              <tr>
                <th scope="col">Agent</th>
                <th scope="col" class="numeric">Calls</th>
                <th scope="col" class="numeric">Avg latency</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="agent in agentList" :key="agent.id">
                <th scope="row">
                  <RouterLink class="row-link" :title="agent.id" :to="{ name: 'AgentDetail', params: { id: agent.id } }">
                    {{ agent.id }}
                  </RouterLink>
                  <div class="agent-meta">
                    <span class="status-badge" :data-status="agent.status">{{ agent.status || 'Unknown' }}</span>
                    <span v-if="agent.model" :title="agent.model">{{ agent.model }}</span>
                    <span v-if="agent.skills?.length">{{ agent.skills.length }} {{ agent.skills.length === 1 ? 'skill' : 'skills' }}</span>
                    <span v-if="agent.tool_count != null" class="agent-setting" title="Enabled plugin tools">
                      {{ agent.tool_count }} {{ agent.tool_count === 1 ? 'tool' : 'tools' }}
                    </span>
                    <span v-if="agent.concurrency != null" class="agent-setting" title="Configured concurrent events per Agent node">
                      Concurrency {{ agent.concurrency }}
                    </span>
                  </div>
                </th>
                <td class="numeric">{{ formatNumber(agent.daily_call_count || 0) }}</td>
                <td class="numeric">{{ agent.daily_call_count > 0 ? formatLatencyMs(agent.daily_avg_latency_ms) : '—' }}</td>
              </tr>
            </tbody>
          </table>
          <p v-else class="dashboard-empty">
            {{ loading.stats ? 'Loading agents…' : lastUpdated ? 'No agents configured.' : 'Agent statistics unavailable.' }}
          </p>
        </section>
      </div>
    </div>
  </div>
</template>

<script setup>
import UpgradeStatus from '../components/UpgradeStatus.vue'
import { ref, reactive, onMounted, onUnmounted, computed, watch } from 'vue'
import { hubApi } from '../api'
import { formatNumber, formatPercent, formatMessagesPerDay, formatLatencyMs } from '../utils/common'
import { useDataCacheStore } from '../stores/dataCache'
import { useDashboardSmartRefresh } from '../composables/useSmartRefresh'
import ClusterNodeList from '../components/ClusterNodeList.vue'
import ProjectTopologyPanel from '../components/Visualization/ProjectTopologyPanel.vue'

// Data cache store
const dataCache = useDataCacheStore()

const llmAvailable = computed(() => dataCache.llmAvailable)

// Reactive state
const loading = reactive({
  projects: false,
  cluster: false,
  changes: false,
  stats: false
})

const projectList = ref([])
const clusterInfo = ref({}) // Store the full cluster info response
const messageData = ref({})
const systemData = ref({})
const pendingChanges = ref([])
const localChanges = ref([])
const pluginStatsData = ref({})
const failureSummary = ref(null)
const agentList = ref([])
const lastUpdated = ref('')
const projectsLoaded = ref(false)
const changesLoaded = ref(false)
const refreshFailed = ref(false)
const trafficRefreshFailed = ref(false)
const localMetricsOnly = ref(false)
const overviewRowLimit = 6
const showAllProjects = ref(false)
const showAllPlugins = ref(false)

const refreshing = computed(() => loading.projects || loading.stats || loading.changes)
const hasMessageData = computed(() => Object.keys(messageData.value).length > 0)
const hasSystemData = computed(() => Object.keys(systemData.value).length > 0)

// Cluster consistency checking
const clusterConsistencyData = ref({})
const clusterConsistencyLoading = ref(false)
const lastProjectComponentRefreshAt = ref(0)
const lastClusterConsistencyRefreshAt = ref(0)

const DASHBOARD_REFRESH_TTLS = {
  projectComponents: 5 * 60 * 1000,
  clusterConsistency: 60 * 1000
}

// Process cluster nodes similar to ClusterStatus.vue
const clusterNodes = computed(() => {
  const nodes = []
  
  // Add current node (self)
  if (clusterInfo.value.self_id) {
    const selfNode = {
      id: clusterInfo.value.self_id,
      address: clusterInfo.value.self_address,
      role: clusterInfo.value.status === 'leader' ? 'leader' : 'follower',
      status: 'active',
      version: clusterInfo.value.version || 'unknown',
      isLeader: clusterInfo.value.status === 'leader',
      isHealthy: true
    }
    
    nodes.push(selfNode)
  }
  
  // Add other cluster nodes
  if (clusterInfo.value.nodes && Array.isArray(clusterInfo.value.nodes)) {
    clusterInfo.value.nodes.forEach(node => {
      if (node.id !== clusterInfo.value.self_id) {
        const processedNode = {
          id: node.id,
          address: node.address,
          role: node.status === 'leader' ? 'leader' : 'follower',
          status: node.is_healthy ? 'active' : 'inactive',
          version: node.version || 'unknown',
          isLeader: node.status === 'leader',
          isHealthy: node.is_healthy
        }
        
        nodes.push(processedNode)
      }
    })
  }
  
  // Sort nodes: leader first, then by address
  return nodes.sort((a, b) => {
    if (a.isLeader && !b.isLeader) return -1
    if (!a.isLeader && b.isLeader) return 1
    return (a.address || a.id).localeCompare(b.address || b.id)
  })
})

// Computed stats
const projectStats = computed(() => {
  const total = projectList.value.length
  const running = projectList.value.filter(p => p.status === 'running').length
  const error = projectList.value.filter(p => p.status === 'error').length
  return { total, running, error }
})

const clusterStats = computed(() => {
  const total = clusterNodes.value.length
  const active = clusterNodes.value.filter(n => n.status === 'active').length
  return { total, active }
})

const agentStats = computed(() => {
  const total = agentList.value.length
  const running = agentList.value.filter(a => a.status === 'running').length
  const dailyCallTotal = agentList.value.reduce((sum, a) => sum + (a.daily_call_count || 0), 0)
  const dailyAvgLatencyMs = dailyCallTotal
    ? agentList.value.reduce((sum, a) => sum + (a.daily_avg_latency_ms || 0) * (a.daily_call_count || 0), 0) / dailyCallTotal
    : null
  return { total, running, dailyCallTotal, dailyAvgLatencyMs }
})

const leaderVersion = computed(() => {
  return clusterNodes.value.find(node => node.isLeader)?.version || ''
})

const projectStatusOrder = { error: 0, running: 2, starting: 3, stopping: 4, stopped: 5 }
function projectPriority(project) {
  if (project.status === 'error') return projectStatusOrder.error
  if (project.mismatch) return 1
  return projectStatusOrder[project.status] ?? 6
}

const orderedProjects = computed(() =>
  [...projectList.value].sort((a, b) =>
    projectPriority(a) - projectPriority(b) || a.id.localeCompare(b.id)
  )
)

const projectTraffic = computed(() => messageData.value.data?.project_breakdown ?? messageData.value.project_breakdown ?? {})
const projectFailures = computed(() => new Map(Object.entries(failureSummary.value?.project_failures ?? {})))

const projectRows = computed(() => {
  const visibleProjects = showAllProjects.value ? orderedProjects.value : orderedProjects.value.slice(0, overviewRowLimit)
  return visibleProjects.map(project => ({
    project,
    traffic: getProjectMessageStats(project.id),
    failures: failureSummary.value ? (projectFailures.value.get(project.id) ?? 0) : null
  }))
})

// Hub total statistics (all projects, not just running) - uses aggregated cluster data
// Focus on Hub's input and output throughput
const hubTotalStats = computed(() => {
  // 检查 data 字段中的汇总数据（后端返回格式）
  if (messageData.value.data && messageData.value.data.total_input_messages !== undefined) {
    return {
      input: messageData.value.data.total_input_messages || 0,
      output: messageData.value.data.total_output_messages || 0,
      total: (messageData.value.data.total_input_messages || 0) + (messageData.value.data.total_output_messages || 0)
    }
  }

  // 兼容旧格式：直接从根级别访问汇总字段
  if (messageData.value.total_input_messages !== undefined) {
    return {
      input: messageData.value.total_input_messages || 0,
      output: messageData.value.total_output_messages || 0,
      total: (messageData.value.total_input_messages || 0) + (messageData.value.total_output_messages || 0)
    }
  }

  // 兼容旧格式：从 project_breakdown 汇总
  let input = 0
  let output = 0
  
  // 检查 data 字段中的 project_breakdown
  if (messageData.value.data && messageData.value.data.project_breakdown) {
    Object.values(messageData.value.data.project_breakdown).forEach(projectData => {
      input += projectData.input || 0
      output += projectData.output || 0
    })
  } else if (messageData.value.project_breakdown) {
    // 兼容直接在根级别的 project_breakdown
    Object.values(messageData.value.project_breakdown).forEach(projectData => {
      input += projectData.input || 0
      output += projectData.output || 0
    })
  }
  
  return {
    input,
    output,
    total: input + output
  }
})

// Check if project has cluster status inconsistency
function hasClusterInconsistency(projectId) {
  if (!clusterConsistencyData.value || !clusterConsistencyData.value.project_states) {
    return false;
  }

  const projectStates = clusterConsistencyData.value.project_states;
  const nodeIds = Object.keys(projectStates);
  
  if (nodeIds.length < 2) {
    return false; // Need at least 2 nodes to have inconsistency
  }

  // Collect all statuses from all nodes, treating "No Data" as "stopped"
  let allStatuses = new Set();
  
  for (const nodeId of nodeIds) {
    const projects = projectStates[nodeId];
    if (projects && Array.isArray(projects)) {
      const project = projects.find(p => p.id === projectId);
      allStatuses.add(project ? project.status : 'stopped'); // missing project = stopped
    } else {
      // Node has no project data - treat as "stopped"
      allStatuses.add('stopped');
    }
  }

  // If there's more than one unique status, it's inconsistent
  return allStatuses.size > 1;
}

function updateProjectList(projects, mismatches) {
  const previousProjects = new Map(projectList.value.map(project => [project.id, project]))
  projectList.value = projects.map(project => {
    const previous = previousProjects.get(project.id)
    const sameConfig = previous && (previous.applied_raw ?? previous.raw) === (project.applied_raw ?? project.raw)
    if (!sameConfig) lastProjectComponentRefreshAt.value = 0
    return {
      ...project,
      components: sameConfig ? previous.components : null,
      mismatch: mismatches ? mismatches.has(project.id) : hasClusterInconsistency(project.id)
    }
  })
}

// Load cluster consistency data in background
async function loadClusterConsistencyData() {
  if (clusterConsistencyLoading.value) {
    return; // Already loading
  }

  clusterConsistencyLoading.value = true;
  try {
    const response = await dataCache.fetchClusterProjectStates(true);
    clusterConsistencyData.value = response || {};
    lastClusterConsistencyRefreshAt.value = Date.now()
    
    // Update mismatch flag for projects
    projectList.value.forEach(project => {
      project.mismatch = hasClusterInconsistency(project.id);
    });
  } catch (error) {
    console.warn('Failed to fetch cluster consistency data:', error);
    clusterConsistencyData.value = {};
  } finally {
    clusterConsistencyLoading.value = false;
  }
}

async function refreshProjectComponentCounts(force = false) {
  const now = Date.now()
  if (!force && now - lastProjectComponentRefreshAt.value < DASHBOARD_REFRESH_TTLS.projectComponents) {
    return
  }

  const componentCountPromises = projectList.value.map(async (project) => {
    try {
      const componentInfo = await hubApi.getProjectComponents(project.id)
      project.components = componentInfo.success ? (componentInfo.totalComponents ?? 0) : null
    } catch (error) {
      console.error(`Error fetching components for project ${project.id}:`, error)
      project.components = null
    }
  })

  await Promise.all(componentCountPromises)
  lastProjectComponentRefreshAt.value = now
}

async function refreshClusterConsistencyIfNeeded(force = false) {
  const now = Date.now()
  if (!force && now - lastClusterConsistencyRefreshAt.value < DASHBOARD_REFRESH_TTLS.clusterConsistency) {
    return
  }

  await loadClusterConsistencyData()
}

// Get message statistics for a specific project from aggregated cluster data
function getProjectMessageStats(projectId) {
  // 首先尝试从 data 字段中获取项目分解数据（后端返回格式）
  if (messageData.value.data && messageData.value.data.project_breakdown && messageData.value.data.project_breakdown[projectId]) {
    const projectData = messageData.value.data.project_breakdown[projectId]
    return {
      input: projectData.input || 0,
      output: projectData.output || 0,
      ruleset: projectData.ruleset || 0 // Now include ruleset processing statistics
    }
  }
  
  // 兼容旧格式：直接从根级别访问项目分解数据
  if (messageData.value.project_breakdown && messageData.value.project_breakdown[projectId]) {
    const projectData = messageData.value.project_breakdown[projectId]
    return {
      input: projectData.input || 0,
      output: projectData.output || 0,
      ruleset: projectData.ruleset || 0 // Now include ruleset processing statistics
    }
  }
  
  // UPDATED: Fallback logic now handles new ProjectNodeSequence format
  // This might happen if we're using project-specific message API endpoints
  let input = 0
  let output = 0
  let ruleset = 0
  
  // Debug info for troubleshooting
  const debugInfo = {
    projectId,
    sequences: [],
    breakdown: { input: [], output: [], ruleset: [] }
  }
  
  // Check if messageData.value.data contains ProjectNodeSequence keys directly
  let sourceData = messageData.value.data || messageData.value
  if (sourceData && typeof sourceData === 'object') {
    for (const [key, componentData] of Object.entries(sourceData)) {
      if (componentData && typeof componentData === 'object' && componentData.component_type) {
        // Use daily_messages for MSG/D display instead of cumulative totals
        const dailyMessages = componentData.daily_messages || 0
        
        // Apply updated matching logic for new ProjectNodeSequence format
        const keyParts = key.split('.')
        
        debugInfo.sequences.push({
          sequence: key,
          type: componentData.component_type,
          messages: dailyMessages,
          parts: keyParts
        })
        
        // Handle both uppercase and lowercase component types from backend
        const componentType = componentData.component_type.toLowerCase()
        
        if (componentType === 'input') {
          // Count input components - ProjectNodeSequence should start with "INPUT.componentId"
          if (keyParts.length === 2 && keyParts[0].toUpperCase() === 'INPUT') {
            input += dailyMessages
            debugInfo.breakdown.input.push({ sequence: key, messages: dailyMessages })
          }
        } else if (componentType === 'output') {
          // Count output components - ProjectNodeSequence should end with "OUTPUT.componentId"
          if (keyParts.length >= 2 && 
              keyParts[keyParts.length - 2].toUpperCase() === 'OUTPUT') {
            output += dailyMessages
            debugInfo.breakdown.output.push({ sequence: key, messages: dailyMessages })
          }
        } else if (componentType === 'ruleset') {
          // Count ruleset components - each ProjectNodeSequence represents a unique ruleset
          // The key itself is the ProjectNodeSequence for this specific ruleset
          ruleset += dailyMessages
          debugInfo.breakdown.ruleset.push({ sequence: key, messages: dailyMessages })
        }
      }
    }
  }
  
  // Log debug info for troubleshooting (only in development)
  if (process.env.NODE_ENV === 'development' && debugInfo.sequences.length > 0) {
            // console.log(`[MSG/D Debug] Project ${projectId}:`, debugInfo)
  }
  
  return { input, output, ruleset }
}

const systemStats = computed(() => {
  if (!systemData.value || Object.keys(systemData.value).length === 0) {
    return { avgCPU: 0, avgMemory: 0, totalGoroutines: 0 }
  }

  // 如果后端返回了聚合字段（旧格式），直接使用
  if (systemData.value.avg_cpu_percent !== undefined) {
    return {
      avgCPU: systemData.value.avg_cpu_percent || 0,
      avgMemory: systemData.value.avg_memory_percent || 0,
      totalGoroutines: systemData.value.total_goroutines || 0
    }
  }

  // 新格式：systemData 为 { nodeID: { cpu_percent, memory_percent, goroutine_count, ... } }
  let nodes = Object.values(systemData.value)
  let totalCPU = 0
  let totalMem = 0
  let totalG = 0
  let count = 0
  nodes.forEach(m => {
    if (m && typeof m === 'object') {
      totalCPU += m.cpu_percent || 0
      totalMem += m.memory_percent || 0
      totalG += m.goroutine_count || 0
      count++
    }
  })
  if (count === 0) {
    return { avgCPU: 0, avgMemory: 0, totalGoroutines: 0 }
  }
  return {
    avgCPU: totalCPU / count,
    avgMemory: totalMem / count,
    totalGoroutines: totalG
  }
})

const configurationLinks = computed(() => [
  { label: 'Pending changes', route: 'PendingChanges', count: pendingChanges.value.length },
  { label: 'Local components to load', route: 'LoadLocalComponents', count: localChanges.value.length }
])

const pluginRows = computed(() =>
  Object.entries(pluginStatsData.value.stats ?? {})
    .map(([name, stats]) => {
      const success = stats.success || 0
      const failure = stats.failure || 0
      return { name, success, failure, total: success + failure }
    })
    .filter(plugin => plugin.total > 0)
    .sort((a, b) => b.failure - a.failure || b.total - a.total || a.name.localeCompare(b.name))
)

const pluginStats = computed(() => {
  const aggregate = messageData.value.data ?? messageData.value
  return {
    totalSuccess: aggregate.total_plugin_success ?? pluginRows.value.reduce((sum, plugin) => sum + plugin.success, 0),
    totalFailure: aggregate.total_plugin_failures ?? pluginRows.value.reduce((sum, plugin) => sum + plugin.failure, 0)
  }
})

const visiblePlugins = computed(() =>
  showAllPlugins.value ? pluginRows.value : pluginRows.value.slice(0, overviewRowLimit)
)

function pluginErrorLogs(plugin) {
  return {
    name: 'ErrorLogs',
    query: { source: 'plugin', date: pluginStatsData.value.date || 'today', plugin }
  }
}

function failureLogs(filters) {
  return {
    name: 'ErrorLogs',
    query: { date: failureSummary.value.date, ...filters }
  }
}

// Fast refresh for stats and numbers only - now uses caching
async function refreshStats() {
  try {
    loading.stats = true
    
    const [messages, plugins, agents, system, current, projects, summary] = await Promise.all([
      dataCache.fetchMessageStats(),
      dataCache.fetchPluginStats(),
      llmAvailable.value ? dataCache.fetchComponents('agents') : [],
      clusterInfo.value.status === 'leader' ? dataCache.fetchSystemMetrics() : null,
      hubApi.getCurrentSystemMetrics().catch(() => null),
      dataCache.fetchComponents('projects').catch(() => null),
      dataCache.fetchErrorLogSummary().catch(() => null)
    ])

    if (Array.isArray(projects) && projectsLoaded.value) updateProjectList(projects)
    trafficRefreshFailed.value = !messages || Object.keys(messages).length === 0
    if (!trafficRefreshFailed.value) messageData.value = messages
    pluginStatsData.value = plugins || {}
    if (summary?.project_failures) failureSummary.value = summary
    agentList.value = agents || []

    // The cluster endpoint wraps per-node metrics. Older responses may provide
    // a flat map or a precomputed average.
    const clusterMetrics = system?.metrics ?? system ?? {}
    const selfId = clusterInfo.value.self_id
    if (clusterMetrics.avg_cpu_percent !== undefined) {
      systemData.value = clusterMetrics
      localMetricsOnly.value = false
    } else {
      const measuredNodes = Object.fromEntries(Object.entries(clusterMetrics).filter(([, node]) =>
        Number.isFinite(node?.cpu_percent) || Number.isFinite(node?.memory_percent)
      ))
      localMetricsOnly.value = Object.keys(measuredNodes).length === 0 && !!current?.current
      if (current?.current && selfId) measuredNodes[selfId] = current.current
      systemData.value = measuredNodes
    }

    const hasActiveTransitions = transitionStates.value.length > 0
    if (!hasActiveTransitions) {
      await Promise.all([
        refreshProjectComponentCounts(),
        refreshClusterConsistencyIfNeeded()
      ])
    }
    
    // Update last updated time
    lastUpdated.value = new Date().toLocaleTimeString()
    refreshFailed.value = false
    
    // Reset error count on success
    resetErrorCount()

  } catch (error) {
    console.error('Failed to refresh stats:', error)
    refreshFailed.value = true
    handleRefreshError(error)
  } finally {
    loading.stats = false
  }
}

// Comprehensive refresh for all data (used on initial load and less frequently) - now uses caching
async function fetchDashboardData() {
  try {
    // Fetch projects and cluster data (structural data that changes less frequently)
    loading.projects = true
    loading.cluster = true
    loading.changes = true
    
    const [projectsResponse, clusterResponse] = await Promise.all([
      dataCache.fetchComponents('projects'),
      dataCache.fetchClusterInfo()
    ])

    let mismatchProjects = new Set()
    if (clusterResponse.status === 'leader') {
      try {
        const projStates = await dataCache.fetchClusterProjectStates()
        /* projStates format: { project_states: { nodeID: [ {id,status} ] } } */
        if (projStates && projStates.project_states) {
          const stateMap = {}
          Object.values(projStates.project_states).forEach(list => {
            if (!Array.isArray(list)) return
            list.forEach(p => {
              if (!stateMap[p.id]) stateMap[p.id] = new Set()
              stateMap[p.id].add(p.status)
            })
          })
          Object.entries(stateMap).forEach(([pid, set]) => {
            if (set.size > 1) mismatchProjects.add(pid)
          })
        }
      } catch (e) {
        console.warn('Failed to fetch cluster project states', e)
      }
    }
 
    updateProjectList(projectsResponse, mismatchProjects)

    projectsLoaded.value = true
    clusterInfo.value = clusterResponse

    // Load cluster consistency data
    await refreshClusterConsistencyIfNeeded(true)
    
    // Now refresh stats (this will also update message and system data)
    await refreshStats()

    // Prime component counts once on full dashboard load.
    await refreshProjectComponentCounts(true)

    // Fetch pending changes and local changes using cache
    try {
      const [pendingResponse, localResponse] = await Promise.all([
        dataCache.fetchPendingChanges(),
        dataCache.fetchLocalChanges()
      ])
      
      pendingChanges.value = pendingResponse || []
      localChanges.value = localResponse || []
      changesLoaded.value = true
    } catch (error) {
      console.error('Failed to fetch changes:', error)
      changesLoaded.value = false
    }

  } catch (error) {
    console.error('Failed to fetch dashboard data:', error)
    refreshFailed.value = true
  } finally {
    loading.projects = false
    loading.cluster = false
    loading.changes = false
  }
}

// Use new smart refresh system
const transitionStates = computed(() => {
  // Check if any projects are in transition state
  return projectList.value.filter(project => 
    project.status === 'starting' || project.status === 'stopping'
  )
})

// Create smart refresh instance
const smartRefresh = useDashboardSmartRefresh(refreshStats, {
  debug: false,
  baseInterval: 60000,    // 1 minute base interval
  fastInterval: 2000,     // 2 second fast interval for transition states
  slowInterval: 300000    // 5 minute slow interval
})

// Extract functions from smart refresh for use in refreshStats
const { resetErrorCount, handleError: handleRefreshError } = smartRefresh

// Global project operation event listener
function handleGlobalProjectOperation(event) {
  if (event.detail && event.detail.timestamp) {
    // console.log('Dashboard received project operation event:', event.detail)
    // Trigger immediate refresh
    smartRefresh.forceRefresh()
  }
}

// Watch transition state changes
watch(transitionStates, (newStates) => {
  smartRefresh.setTransitionStates(newStates)
}, { immediate: true })

function refreshDashboard() {
  if (refreshing.value) return
  dataCache.clearAll()
  fetchDashboardData()
}

function handleKeyDown(event) {
  if ((event.key === 'r' || event.key === 'R') && event.shiftKey) {
    refreshDashboard()
    event.preventDefault()
  }
}

// Lifecycle
onMounted(async () => {
  await dataCache.fetchFeatures()
  fetchDashboardData()
  
  // Add keyboard event listener for manual actions
  window.addEventListener('keydown', handleKeyDown)
  
  // Add global project operation listener for immediate updates
  window.addEventListener('projectOperation', handleGlobalProjectOperation)
})

onUnmounted(() => {
  // Remove keyboard event listener
  window.removeEventListener('keydown', handleKeyDown)
  
  // Remove global project operation listener
  window.removeEventListener('projectOperation', handleGlobalProjectOperation)
})
</script>

<style scoped>
.dashboard {
  container-type: inline-size;
  height: 100%;
  overflow: auto;
}

.dashboard-content {
  display: grid;
  gap: 20px;
  padding: 26px clamp(14px, 2.2cqw, 36px) 36px;
}

.overview-header,
.overview-actions,
.traffic-header,
.panel-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}

.overview-header,
.overview-actions {
  flex-wrap: wrap;
}

.updated-text,
.panel-heading > span,
.workload-summary {
  color: var(--workspace-muted);
  font-size: 0.78rem;
}

.updated-text {
  font-variant-numeric: tabular-nums;
}

.refresh-warning {
  padding: 9px 13px;
  background: #fff2df;
  border: 1px solid #e9cb9c;
  border-radius: 8px;
  color: #784507;
  font-size: 0.82rem;
}

.traffic-panel {
  background: linear-gradient(110deg, #14263e 0%, #1a3457 100%);
  border-radius: var(--workspace-radius);
  color: #fff;
  padding: 17px 24px 19px;
}

.traffic-header {
  margin-bottom: 16px;
}

.traffic-header h2,
.panel-heading h2 {
  font-size: 0.98rem;
  font-weight: 650;
  letter-spacing: -0.015em;
}

.traffic-header > span,
.traffic-metrics dt,
.traffic-metrics dd span {
  color: #c6d5e8;
  font-size: 0.77rem;
}

.traffic-metrics,
.cluster-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  font-variant-numeric: tabular-nums;
}

.traffic-metrics { grid-template-columns: repeat(5, minmax(0, 1fr)); }

.traffic-metrics > div + div {
  border-inline-start: 1px solid rgb(216 231 255 / 23%);
  padding-inline-start: 20px;
}

.traffic-metrics dd {
  font-size: clamp(1.25rem, 3.3cqw, 2rem);
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.04em;
  margin-top: 4px;
}

.traffic-metrics dd span {
  font-weight: 500;
  letter-spacing: 0;
}

.traffic-warning dd {
  color: #ffca91;
}

.metric-link {
  color: inherit;
  text-decoration: underline;
  text-decoration-color: rgb(255 255 255 / 42%);
  text-underline-offset: .14em;
}

.metric-link:hover { text-decoration-color: currentColor; }

.dashboard-grid {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(250px, 1fr);
  align-items: start;
  gap: 16px;
}

.operations-column {
  display: grid;
  gap: 16px;
}

.panel-heading {
  min-height: 53px;
  padding: 12px 18px;
}

.text-action {
  color: var(--workspace-link);
  font-size: 0.78rem;
  font-weight: 600;
  text-align: start;
}

.text-action:hover,
.row-link:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}

.panel-footer {
  border-top: 1px solid var(--workspace-line);
  padding: 11px 18px;
}

.project-table,
.plugin-table,
.agent-table {
  table-layout: fixed;
}

.project-column { width: 31%; }
.status-column { width: 17%; }
.components-column { width: 16%; }

.plugin-table :is(th, td):first-child { width: 62%; }
.agent-table :is(th, td):first-child { width: 58%; }

.row-link {
  display: inline-block;
  max-width: 100%;
  vertical-align: middle;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--workspace-ink);
  font-weight: 600;
}

.row-link:hover {
  color: var(--workspace-link);
}

.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border-radius: 5px;
  padding: 2px 6px;
  color: #4c5a70;
  background: #edf1f6;
  font-size: 0.72rem;
  font-weight: 600;
  line-height: 1.4;
  text-transform: capitalize;
}

.status-badge::before {
  content: "";
  width: 5px;
  height: 5px;
  flex-shrink: 0;
  border-radius: 50%;
  background: currentColor;
}

.status-badge[data-status="running"] { color: #176047; background: #e6f4ed; }
.status-badge[data-status="error"] { color: #a42b41; background: #faeaf0; }
.panel-heading .status-badge { text-transform: none; }
.status-badge[data-status="starting"] { color: #2357a3; background: #e9f1fd; }
.status-badge[data-status="stopping"] { color: #8b530c; background: #fff1de; }

.status-note {
  display: block;
  margin-top: 3px;
  color: #8b530c;
  font-size: 0.72rem;
}

.mobile-project-status {
  display: none;
}

.cluster-metrics {
  grid-template-columns: repeat(3, minmax(0, 1fr));
  padding: 0 18px 13px;
  gap: 7px;
}

.cluster-metrics dt {
  color: var(--workspace-muted);
  font-size: 0.72rem;
}

.cluster-metrics dd {
  font-weight: 650;
  font-size: 1.07rem;
}

.cluster-metrics dd span {
  color: var(--workspace-muted);
  font-size: 0.8rem;
  font-weight: 500;
}

.configuration-link {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto 7px;
  gap: 9px;
  align-items: center;
  padding: 10px 18px;
  border-top: 1px solid var(--workspace-line);
  font-size: 0.82rem;
  font-weight: 550;
}

.configuration-link:hover {
  background: #f6f9ff;
  color: var(--workspace-link);
}

.configuration-link:last-child {
  border-radius: 0 0 var(--workspace-radius) var(--workspace-radius);
}

.change-count {
  min-width: 22px;
  padding: 2px 5px;
  text-align: center;
  background: #edf1f6;
  border-radius: 5px;
  color: var(--workspace-muted);
  font-size: 0.72rem;
  font-variant-numeric: tabular-nums;
}

.change-count-pending {
  background: #fff1de;
  color: #8b530c;
  font-weight: 650;
}

.row-chevron {
  width: 6px;
  height: 6px;
  transform: rotate(-45deg);
  border-bottom: 1px solid currentColor;
  border-right: 1px solid currentColor;
}

.workloads-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.workloads-grid-single {
  grid-template-columns: minmax(0, 1fr);
}

.workload-summary {
  padding: 0 18px 11px;
}

.agent-meta {
  display: flex;
  gap: 4px 7px;
  flex-wrap: wrap;
  margin-top: 4px;
  align-items: center;
  color: var(--workspace-muted);
  font-size: 0.7rem;
  font-weight: 400;
  overflow-wrap: anywhere;
}

.agent-setting { white-space: nowrap; }

.failed-value {
  color: #a42b41;
  font-weight: 650;
  text-decoration: underline;
  text-decoration-color: #d9a8b2;
  text-underline-offset: 3px;
}

.failed-value:hover { text-decoration-color: currentColor; }

.dashboard-empty {
  padding: 12px 18px 18px;
  color: var(--workspace-muted);
  font-size: 0.82rem;
}

@container (max-width: 940px) {
  .dashboard-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .operations-column {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
  }
}

@container (max-width: 565px) {
  .dashboard-content { gap: 14px; padding-block-start: 16px; }
  .operations-column { grid-template-columns: minmax(0, 1fr); }
  .traffic-panel { padding: 14px; }
  .traffic-header { align-items: baseline; margin-bottom: 12px; }
  .traffic-metrics { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
  .traffic-metrics > div + div { padding-inline-start: 12px; }
  .traffic-metrics > div:nth-child(4) { border: 0; padding-inline-start: 0; }
  .project-table .project-column { width: 43%; }
  .project-table :is(.project-status-cell, .project-components-cell, .status-column, .components-column) { display: none; }
  .mobile-project-status { display: block; margin-top: 4px; }
  .workspace-table :is(th, td) { padding-inline: 6px; }
  .workspace-table :is(th, td):first-child { padding-inline-start: 12px; }
  .workspace-table :is(th, td):last-child { padding-inline-end: 12px; }
}
</style>
