<template>
  <button type="button" class="version" :class="{ available: state?.available || running }"
          @click="showUpdates">
    {{ running && error ? 'Upgrading · Reconnecting…' : !state && error ? 'Version unavailable' : versionLabel(state) }}
    <span v-if="latestInstalled" class="tag">Latest</span>
  </button>
  <WorkspaceDialog v-if="open" title="HUB updates" size="lg" @close="closeUpdates">
    <div class="updates">
      <div class="row">
        <strong>Installed {{ state?.self.version || '—' }}</strong>
        <span v-if="latestInstalled" class="tag">Latest</span>
        <a v-else-if="state?.latest" :href="repository + '/releases/tag/' + state.latest"
           target="_blank" rel="noopener noreferrer">Release {{ state.latest }} ↗</a>
      </div>
      <div v-if="bar" class="stages">
        <div v-for="(step, index) in bar.segments" :key="step.name" :class="{ active: bar.stage === index }">
          <div class="row">{{ step.name }} <span>{{ step.label }}</span></div>
          <div class="track" role="progressbar" :aria-label="step.name" :aria-valuetext="step.label"
               :aria-valuenow="step.value === null ? undefined : Math.floor(step.value * 100)">
            <div :style="{ width: (step.value ?? 0) * 100 + '%' }"></div>
          </div>
        </div>
      </div>
      <p v-if="!running && (error || state?.error)" role="alert" class="warning">{{ error || state.error }}</p>
      <p v-if="state?.job" role="status" :class="{ warning: state.job.status === 'failed' }">
        {{ state.job.target }} · {{ (running && error) || bar?.message || state.job.message }}
      </p>
      <p v-if="running" class="note">Updates continue if you close this dialog.</p>
      <template v-else-if="state">
        <p v-if="!state.self.leader" class="note">Open the leader dashboard to manage upgrades.</p>
        <ul>
          <li v-for="node in state.nodes" :key="node.id">
            <div class="row">
              <span>{{ node.id }} · {{ node.leader ? 'Leader' : 'Follower' }}</span>
              <span class="node-version">
                {{ node.version || 'Unknown' }}
                <span v-if="isLatestVersion(state, node.version)" class="tag">Latest</span>
                <template v-else-if="targets.includes(node)"> → {{ state.latest }}</template>
              </span>
            </div>
            <small v-if="node.block">{{ node.block }}</small>
          </li>
        </ul>
        <p v-if="blocked" class="warning">Resolve the blocked nodes before upgrading.</p>
        <p v-else-if="targets.length" class="note">
          All outdated online nodes verify their downloads first. Followers restart one at a time, then the leader if needed.
        </p>
        <p v-else-if="state.pending" class="note">Release files are still being published. HUB checks again in a minute.</p>
      </template>
      <section v-if="comparison" class="changes">
        <div class="row">
          <strong>What's changed <small v-if="changes?.commits?.length">({{ changes.commits.length }})</small></strong>
          <a v-if="changes?.base" :href="`${repository}/compare/${changes.base}...${changes.target}`"
             target="_blank" rel="noopener noreferrer">{{ changes.base }} → {{ changes.target }} ↗</a>
        </div>
        <ul v-if="changes?.commits?.length">
          <li v-for="commit in changes.commits" :key="commit.sha">
            <a :href="`${repository}/commit/${commit.sha}`" target="_blank" rel="noopener noreferrer">
              <code>{{ commit.sha.slice(0, 7) }}</code>
            </a>
            <span>{{ commit.title }}</span>
          </li>
        </ul>
        <p v-else-if="changes?.commits">No new commits between these versions.</p>
        <p v-else>{{ changes ? 'Commit list unavailable. See GitHub for details.' : 'Loading commits…' }}</p>
      </section>
      <RouterLink :to="{ name: 'OperationsHistory', query: { operation_type: 'upgrade' } }" @click="open = false">Upgrade history →</RouterLink>
    </div>
    <template #actions>
      <button type="button" class="workspace-button" @click="closeUpdates">
        {{ reloadNeeded && !running ? 'Reload dashboard' : 'Close' }}
      </button>
      <button v-if="targets.length && !reloadNeeded" type="button" class="workspace-button install" :disabled="busy || blocked || !!error"
              @click="start">Upgrade all {{ targets.length }} {{ targets.length === 1 ? 'node' : 'nodes' }}</button>
    </template>
  </WorkspaceDialog>
</template>

<script>
// Remember the observed job across dashboard navigation, but not a page reload.
let observedJobId
</script>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { hubApi } from '../api'
import { isLatestVersion, upgradeComparison, upgradeProgress, upgradeTargets, versionLabel } from '../utils/upgrade'
import WorkspaceDialog from './WorkspaceDialog.vue'

const state = ref(null)
const busy = ref(false)
const open = ref(false)
const error = ref('')
const running = computed(() => state.value?.job?.status === 'running')
const reloadNeeded = ref(false)
const bar = computed(() => running.value ? upgradeProgress(state.value) : null)
const targets = computed(() => upgradeTargets(state.value))
const blocked = computed(() => targets.value.some(node => node.block || !node.version))
const latestInstalled = computed(() => !error.value && !state.value?.available && isLatestVersion(state.value, state.value?.self?.version))
const repository = 'https://github.com/EBWi11/AgentSmith-HUB'
const changes = ref(null)
const comparison = computed(() => open.value && upgradeComparison(state.value))
// The same range survives progress polls and the transition into a running job.
watch(() => comparison.value?.key, async (_, __, onCleanup) => {
  changes.value = null
  if (!comparison.value) return
  const { target } = comparison.value
  let stale = false
  onCleanup(() => { stale = true })
  const result = await hubApi.getUpgradeChanges().catch(() => null)
  if (!stale) changes.value = result?.target === target ? result : {}
})
let timer
let reloadTimer
let disposed = false

function showUpdates() {
  open.value = true
  // Refresh cluster membership even when the release metadata is cached.
  if (!running.value) check()
}

function closeUpdates() {
  open.value = false
  if (!running.value && reloadNeeded.value) reloadDashboard()
}

function schedule() {
  clearTimeout(timer)
  const delay = running.value ? 2000 : state.value?.pending ? 60_000 : 15 * 60_000
  if (!disposed) timer = setTimeout(() => check(), delay)
}

function reloadDashboard() {
  clearTimeout(reloadTimer)
  observedJobId = undefined
  window.location.reload()
}

function scheduleReload(delay = 2000) {
  if (reloadNeeded.value) return
  reloadNeeded.value = true
  reloadTimer = setTimeout(reloadDashboard, delay)
}

async function check() {
  if (busy.value) return
  busy.value = true
  try {
    const next = await hubApi.getUpgradeStatus()
    if (disposed) return
    state.value = next
    if (running.value) {
      clearTimeout(reloadTimer)
      reloadNeeded.value = false
      observedJobId = next.job.id
    } else if (observedJobId && next.job?.id === observedJobId) {
      scheduleReload(next.job.status === 'failed' ? 5000 : 2000)
    }
    error.value = ''
  } catch {
    error.value = running.value ? 'Reconnecting to HUB…' : 'Version check unavailable. Try again.'
  } finally {
    busy.value = false
    schedule()
  }
}

async function start() {
  if (busy.value || !targets.value.length || blocked.value) return
  busy.value = true
  error.value = ''
  try {
    state.value.job = await hubApi.startUpgrade({
      target: state.value.latest, scope: 'cluster', nodes: targets.value.map(node => node.id)
    })
    observedJobId = state.value.job.id
  } catch (e) {
    error.value = e.response?.data?.message || 'Request not confirmed. Check the upgrade history before retrying.'
  } finally {
    busy.value = false
    schedule()
  }
}

onMounted(() => check())
onUnmounted(() => { disposed = true; clearTimeout(timer); clearTimeout(reloadTimer) })
</script>

<style scoped>
.version {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: .78rem;
  font-weight: 550;
  color: var(--workspace-muted);
  padding: 4px 0;
}
.version:hover, .version.available, .updates a { color: var(--workspace-accent, #245ac3); }
.version:hover, .updates a:hover { text-decoration: underline; }
.tag {
  color: #1f7a4d;
  background: #e6f4ed;
  border-radius: 999px;
  padding: 2px 7px;
  font-size: .66rem;
  font-weight: 700;
  letter-spacing: .04em;
  text-transform: uppercase;
}
.updates { display: grid; gap: 16px; font-size: .88rem; line-height: 1.55; }
.row { display: flex; gap: 8px; flex-wrap: wrap; justify-content: space-between; align-items: center; }
.updates p, .updates small { color: var(--workspace-muted); overflow-wrap: anywhere; }
.updates .note { font-size: .8rem; }
.updates li { border-top: 1px solid var(--workspace-line); padding: 9px 0; }
.node-version { display: inline-flex; align-items: center; gap: 7px; font-variant-numeric: tabular-nums; }
.changes { display: grid; gap: 8px; }
.changes ul { max-height: 220px; overflow-y: auto; }
.changes li { display: flex; align-items: baseline; gap: 12px; font-size: .82rem; overflow-wrap: anywhere; }
.changes code { white-space: nowrap; }
.stages { display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px; font-size: .75rem; font-variant-numeric: tabular-nums; }
.stages .row { gap: 2px; }
.stages span { color: var(--workspace-muted); }
.stages .active { color: var(--workspace-accent, #245ac3); }
.track { position: relative; height: 5px; overflow: hidden; border-radius: 4px; background: var(--workspace-line); margin-top: 6px; }
.track div { height: 100%; background: var(--workspace-accent, #245ac3); transition: width .35s ease; }
.active .track::after { content: ''; position: absolute; inset: 0; background: #245ac32b; animation: waiting 1.6s ease-in-out infinite alternate; }
@keyframes waiting { from { opacity: .2; } to { opacity: 1; } }
@media (max-width: 415px) { .stages .row { flex-direction: column; align-items: flex-start; } }
@media (prefers-reduced-motion: reduce) { .active .track::after { animation: none; } .track div { transition: none; } }
.updates .warning { color: #b43127; }
.workspace-button.install { background: #245ac3; border-color: #245ac3; color: white; }
</style>
