<template>
  <div class="workspace-page">
    <div class="workspace-page-content cluster-page">
      <header class="workspace-page-heading">
        <h1 class="workspace-title">Cluster Nodes</h1>
        <div class="workspace-page-actions">
          <span class="workspace-caption" role="status">{{ loading ? 'Refreshing…' : updatedAt ? `Updated ${updatedAt}` : '' }}</span>
          <button type="button" class="workspace-button" :disabled="loading" @click="refresh">Refresh</button>
        </div>
      </header>

      <p v-if="error" class="workspace-note" data-tone="error" role="alert">{{ error }}</p>

      <dl class="cluster-overview" aria-label="Cluster overview">
        <div>
          <dt>Healthy nodes</dt>
          <dd>{{ nodes.length ? healthyCount : '—' }} <small v-if="nodes.length">/ {{ nodes.length }}</small></dd>
        </div>
        <div>
          <dt>Version mismatches</dt>
          <dd :class="{ 'cluster-attention': mismatchCount }">{{ nodes.length ? mismatchCount : '—' }}</dd>
        </div>
        <div>
          <dt>Leader version</dt>
          <dd class="cluster-build">{{ leaderVersion || '—' }}</dd>
        </div>
      </dl>

      <section aria-labelledby="node-list-heading">
        <div class="cluster-toolbar">
          <div class="flex items-baseline gap-2">
            <h2 id="node-list-heading">Nodes</h2>
            <span class="workspace-caption">{{ filteredNodes.length }} of {{ nodes.length }}</span>
          </div>
          <div class="cluster-filters">
            <input v-model="searchQuery" type="search" class="workspace-field" aria-label="Search nodes" placeholder="Search address or ID">
            <select v-model="versionFilter" class="workspace-field" aria-label="Version status">
              <option value="all">All versions</option>
              <option value="mismatch">Version mismatch</option>
              <option value="match">Version match</option>
              <option value="unknown">Unknown version</option>
            </select>
            <button v-if="searchQuery || versionFilter !== 'all'" type="button" class="workspace-button" @click="clearFilters">
              Clear filters
            </button>
          </div>
        </div>

        <p v-if="!filteredNodes.length" class="workspace-panel workspace-empty">
          {{ loading ? 'Loading nodes…' : nodes.length ? 'No nodes match these filters.' : 'No cluster nodes available.' }}
        </p>

        <div v-else class="cluster-node-grid">
          <article v-for="node in filteredNodes" :key="node.id" class="workspace-panel cluster-node">
            <header class="cluster-node-heading">
              <div class="min-w-0">
                <span class="node-role" :class="{ 'node-leader': node.isLeader }">{{ node.isLeader ? 'Leader' : 'Follower' }}</span>
                <h3>{{ node.address }}</h3>
                <p v-if="node.address !== node.id" class="workspace-caption node-id">{{ node.id }}</p>
              </div>
              <span class="workspace-badge" :data-tone="node.isHealthy ? 'success' : 'error'">
                {{ node.isHealthy ? 'Healthy' : 'Unhealthy' }}
              </span>
            </header>

            <dl class="cluster-node-metrics">
              <div>
                <dt>Events in today</dt>
                <dd :title="node.traffic?.input_messages?.toLocaleString()">{{ formatCount(node.traffic?.input_messages ?? node.traffic?.INPUT_messages) }}</dd>
              </div>
              <div>
                <dt>Events out today</dt>
                <dd :title="node.traffic?.output_messages?.toLocaleString()">{{ formatCount(node.traffic?.output_messages ?? node.traffic?.OUTPUT_messages) }}</dd>
              </div>
              <div>
                <dt>CPU</dt>
                <dd :class="node.metrics?.cpu_percent > 60 ? getCPUColor(node.metrics.cpu_percent) : null">{{ formatUsage(node.metrics?.cpu_percent) }}</dd>
              </div>
              <div>
                <dt>Memory</dt>
                <dd :class="node.metrics?.memory_percent > 70 ? getMemoryColor(node.metrics.memory_percent) : null">
                  {{ formatUsage(node.metrics?.memory_percent) }}
                  <small v-if="Number.isFinite(node.metrics?.memory_used_mb)">{{ node.metrics.memory_used_mb.toFixed(0) }} MB</small>
                </dd>
              </div>
              <div>
                <dt>Goroutines</dt>
                <dd>{{ formatCount(node.metrics?.goroutine_count) }}</dd>
              </div>
              <div>
                <dt>Last seen</dt>
                <dd>{{ node.lastSeen ? formatTimeAgo(node.lastSeen) : '—' }}</dd>
              </div>
            </dl>

            <footer class="cluster-node-footer">
              <span>Version <code v-if="node.version">{{ node.version }}</code><template v-else> unavailable</template></span>
              <span v-if="node.versionStatus === 'mismatch'" class="workspace-badge" data-tone="warning">Version mismatch</span>
              <span v-else-if="node.version && node.versionStatus === 'unknown'" class="workspace-caption">Version comparison unavailable</span>
            </footer>
          </article>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { hubApi } from '../api'
import { useDataCacheStore } from '../stores/dataCache'
import { formatMessagesPerDay, formatTimeAgo, getCPUColor, getMemoryColor } from '../utils/common'

const dataCache = useDataCacheStore()
const searchQuery = ref('')
const versionFilter = ref('all')
const loading = ref(false)
const error = ref('')
const updatedAt = ref('')
const clusterInfo = ref({})
const nodeTraffic = ref({})
const systemMetrics = ref({})

function knownVersion(version) {
  return version && version !== 'unknown' && version !== 'follower' ? version : ''
}

const clusterNodes = computed(() => {
  const cluster = clusterInfo.value
  const peers = Array.isArray(cluster.nodes) ? cluster.nodes.filter(node => node.id !== cluster.self_id) : []
  if (!cluster.self_id) return peers
  return [{
    id: cluster.self_id,
    address: cluster.self_address,
    status: cluster.status,
    is_healthy: true,
    version: cluster.version
  }, ...peers]
})

const leaderVersion = computed(() => knownVersion(clusterNodes.value.find(node => node.status === 'leader')?.version))

const nodes = computed(() => clusterNodes.value.map(node => {
  const version = knownVersion(node.version)
  const versionStatus = !version || !leaderVersion.value ? 'unknown' : version === leaderVersion.value ? 'match' : 'mismatch'

  return {
    id: node.id,
    address: node.address || node.id,
    isLeader: node.status === 'leader',
    isHealthy: !!node.is_healthy,
    version,
    versionStatus,
    lastSeen: node.id === clusterInfo.value.self_id ? new Date() : node.last_seen ? new Date(node.last_seen * 1000) : null,
    traffic: nodeTraffic.value[node.id],
    metrics: systemMetrics.value[node.id]
  }
}).sort((a, b) => Number(b.isLeader) - Number(a.isLeader) || a.address.localeCompare(b.address)))

const healthyCount = computed(() => nodes.value.filter(node => node.isHealthy).length)
const mismatchCount = computed(() => nodes.value.filter(node => node.versionStatus === 'mismatch').length)
const filteredNodes = computed(() => {
  const query = searchQuery.value.trim().toLowerCase()
  return nodes.value.filter(node =>
    (versionFilter.value === 'all' || node.versionStatus === versionFilter.value) &&
    (!query || node.address.toLowerCase().includes(query) || node.id.toLowerCase().includes(query))
  )
})

function clearFilters() {
  searchQuery.value = ''
  versionFilter.value = 'all'
}

function formatCount(value) {
  return Number.isFinite(value) ? formatMessagesPerDay(value) : '—'
}

function formatUsage(value) {
  return Number.isFinite(value) ? `${value.toFixed(1)}%` : '—'
}

async function refresh() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const cluster = await dataCache.fetchClusterInfo(true)
    if (!cluster?.self_id && !Array.isArray(cluster?.nodes)) throw new Error('Missing cluster response')
    const [traffic, system, local] = await Promise.allSettled([
      hubApi.getAllNodeDailyMessages(),
      cluster.status === 'leader' ? dataCache.fetchSystemMetrics(true) : null,
      hubApi.getCurrentSystemMetrics()
    ])

    clusterInfo.value = cluster
    nodeTraffic.value = traffic.value?.data ?? {}
    systemMetrics.value = { ...system.value?.metrics }
    if (local.value?.current && cluster.self_id) systemMetrics.value[cluster.self_id] = local.value.current
    updatedAt.value = new Date().toLocaleTimeString()
  } catch (cause) {
    console.error('Failed to load cluster information', cause)
    error.value = nodes.value.length ? 'Refresh failed. Showing the last available nodes.' : 'Could not load cluster information.'
  } finally {
    loading.value = false
  }
}

onMounted(refresh)
</script>

<style scoped>
.cluster-page { container-type: inline-size; }

.cluster-overview {
  display: grid;
  grid-template-columns: 1fr 1fr 1.25fr;
  padding: 19px 23px;
  border-radius: var(--workspace-radius);
  color: #fff;
  background: linear-gradient(110deg, #14263e, #1a3457);
}

.cluster-overview > div + div {
  border-inline-start: 1px solid rgb(216 231 255 / 23%);
  padding-inline-start: 16px;
}

.cluster-overview dt,
.cluster-overview small {
  color: #c6d5e8;
  font-size: .78rem;
  font-weight: 500;
}

.cluster-overview dd {
  margin-top: 4px;
  font-size: clamp(1.24rem, 4cqw, 1.8rem);
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.cluster-overview .cluster-build { font-size: 1.2rem; overflow-wrap: anywhere; }
.cluster-attention { color: #ffca91; }

.cluster-toolbar,
.cluster-filters,
.cluster-node-heading,
.cluster-node-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
}

.cluster-toolbar { flex-wrap: wrap; margin-bottom: 12px; }
.cluster-toolbar h2 { font-size: 1.04rem; font-weight: 680; }
.cluster-filters { flex-wrap: wrap; }
.cluster-filters .workspace-field { width: auto; max-width: 100%; min-height: 34px; }

.cluster-node-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr));
  gap: 14px;
}

.cluster-node { display: flex; flex-direction: column; }

.cluster-node-heading { padding: 17px 18px 12px; align-items: flex-start; }
.cluster-node-heading h3 { font-size: 1.14rem; font-weight: 700; overflow-wrap: anywhere; }
.node-id { overflow-wrap: anywhere; }

.node-role {
  display: inline-block;
  color: var(--workspace-muted);
  font-size: .73rem;
  font-weight: 650;
}

.node-leader { color: var(--workspace-link); }

.cluster-node-metrics {
  flex: 1;
  align-content: start;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  padding: 14px 18px;
  border-block: 1px solid var(--workspace-line);
  background: var(--workspace-subtle);
  font-variant-numeric: tabular-nums;
}

.cluster-node-metrics dt { color: var(--workspace-muted); font-size: .72rem; }
.cluster-node-metrics dd { font-size: .92rem; font-weight: 650; }
.cluster-node-metrics small { display: block; color: var(--workspace-muted); font-size: .69rem; font-weight: 400; }

.cluster-node-footer {
  min-height: 47px;
  flex-wrap: wrap;
  padding: 9px 18px;
  color: var(--workspace-muted);
  font-size: .77rem;
}

.cluster-node-footer code { color: var(--workspace-ink); overflow-wrap: anywhere; }

@container (max-width: 520px) {
  .cluster-overview { padding: 12px; }
  .cluster-overview > div + div { padding-inline-start: 8px; }
  .cluster-overview dt { font-size: .68rem; }
  .cluster-overview .cluster-build { font-size: .91rem; }
  .cluster-toolbar, .cluster-filters { align-items: flex-start; }
  .cluster-filters input { flex: 1 1 120px; min-width: 0; }
}
</style>
