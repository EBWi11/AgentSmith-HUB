<template>
  <button type="button" class="version" :class="{ available: state?.available || running }"
          @click="showUpdates">
    {{ running && error ? 'Upgrading · Reconnecting…' : !state && error ? 'Version unavailable' : versionLabel(state) }}
  </button>
  <WorkspaceDialog v-if="open" title="HUB updates" :size="comparison ? 'md' : 'sm'" @close="closeUpdates">
    <div class="updates">
      <div class="row">
        <strong>Installed {{ state?.self.version || '—' }}</strong>
        <a v-if="state?.latest" :href="repository + '/releases/tag/' + state.latest"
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
      <p v-if="running">Updates continue if you close this dialog. The dashboard reconnects automatically.</p>
      <template v-else-if="state">
        <p v-if="!state.self.leader">Open the leader dashboard to manage upgrades.</p>
        <label v-else-if="state.available && state.nodes.length > 1" class="row">
          Upgrade scope
          <select v-model="scope" :disabled="busy">
            <option value="cluster">Online cluster</option>
            <option value="leader">Leader only</option>
          </select>
        </label>
        <ul>
          <li v-for="node in state.nodes" :key="node.id">
            <div class="row">
              <span>{{ node.id }} · {{ node.leader ? 'Leader' : 'Follower' }}</span>
              <span>{{ node.version || 'Unknown' }}<template v-if="targets.includes(node)"> → {{ state.latest }}</template></span>
            </div>
            <small v-if="node.block">{{ node.block }}</small>
          </li>
        </ul>
        <p v-if="targets.length && !blocked">
          All selected nodes verify their downloads before any restart. Followers restart one at a time, then the leader if selected.
          Processing pauses on each restarting node. A failure stops the rollout and leaves upgraded nodes in place.
        </p>
        <p v-else-if="blocked" class="warning">Resolve the issues on the selected nodes before upgrading.</p>
        <p v-else-if="state.pending">Release files are still being published. HUB will check again in a minute.</p>
        <p v-else-if="state.self.version === state.latest">This node is up to date.</p>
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
      <button v-if="running || reloadNeeded" type="button" class="workspace-button" @click="closeUpdates">
        {{ running ? 'Close' : 'Reload dashboard' }}
      </button>
      <button v-else type="button" class="workspace-button" :disabled="busy" @click="check(true)">Check again</button>
      <button v-if="targets.length" type="button" class="workspace-button install" :disabled="busy || blocked || !!error"
              @click="start">Upgrade {{ targets.length }} {{ targets.length === 1 ? 'node' : 'nodes' }}</button>
    </template>
  </WorkspaceDialog>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { hubApi } from '../api'
import { upgradeComparison, upgradeProgress, upgradeTargets, versionLabel } from '../utils/upgrade'
import WorkspaceDialog from './WorkspaceDialog.vue'

const state = ref(null)
const busy = ref(false)
const open = ref(false)
const error = ref('')
const scope = ref('cluster')
const running = computed(() => state.value?.job?.status === 'running')
const observedJob = ref(null)
const reloadNeeded = ref(false)
const bar = computed(() => running.value || observedJob.value === state.value?.job?.id ? upgradeProgress(state.value) : null)
const targets = computed(() => upgradeTargets(state.value, scope.value))
const blocked = computed(() => targets.value.some(node => node.block || !node.version))
const repository = 'https://github.com/EBWi11/AgentSmith-HUB'
const changes = ref(null)
const comparison = computed(() => open.value && upgradeComparison(state.value, scope.value))
// The same range survives progress polls and the transition into a running job.
watch(() => comparison.value?.key, async (_, __, onCleanup) => {
  changes.value = null
  if (!comparison.value) return
  const { scope, target } = comparison.value
  let stale = false
  onCleanup(() => { stale = true })
  const result = await hubApi.getUpgradeChanges(scope).catch(() => null)
  if (!stale) changes.value = result?.target === target ? result : {}
})
let timer
let disposed = false

function showUpdates() {
  open.value = true
  // Refresh cluster membership even when the release metadata is cached.
  if (!running.value) check()
}

function closeUpdates() {
  open.value = false
  if (!running.value && reloadNeeded.value) window.location.reload()
}

function schedule() {
  clearTimeout(timer)
  const delay = running.value ? 2000 : state.value?.pending ? 60_000 : 15 * 60_000
  if (!disposed) timer = setTimeout(() => check(), delay)
}

async function check(refresh = false) {
  if (busy.value) return
  busy.value = true
  try {
    const next = await hubApi.getUpgradeStatus(refresh)
    if (disposed) return
    // The leader can return with the new binary before followers have
    // resynchronized. Keep the dialog open until we know the final result.
    if (running.value && state.value.self.version !== next.self.version) reloadNeeded.value = true
    state.value = next
    if (running.value) observedJob.value = next.job.id
    else if (reloadNeeded.value && !open.value) window.location.reload()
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
      target: state.value.latest, scope: scope.value, nodes: targets.value.map(node => node.id)
    })
    observedJob.value = state.value.job.id
  } catch (e) {
    error.value = e.response?.data?.message || 'Request not confirmed. Check the upgrade history before retrying.'
  } finally {
    busy.value = false
    schedule()
  }
}

onMounted(() => check())
onUnmounted(() => { disposed = true; clearTimeout(timer) })
</script>

<style scoped>
.version {
  font-size: .78rem;
  font-weight: 550;
  color: var(--workspace-muted);
  padding: 4px 0;
}
.version:hover, .version.available, .updates a { color: var(--workspace-accent, #245ac3); }
.version:hover, .updates a:hover { text-decoration: underline; }
.updates { display: grid; gap: 16px; font-size: .88rem; line-height: 1.55; }
.row { display: flex; gap: 8px; flex-wrap: wrap; justify-content: space-between; align-items: center; }
.updates p, .updates small { color: var(--workspace-muted); overflow-wrap: anywhere; }
.updates li { border-top: 1px solid var(--workspace-line); padding: 9px 0; }
.changes { display: grid; gap: 8px; }
.changes ul { max-height: 165px; overflow-y: auto; }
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
.updates select { border: 1px solid var(--workspace-line); padding: 5px 8px; border-radius: 7px; }
.updates .warning { color: #b43127; }
.workspace-button.install { background: #245ac3; border-color: #245ac3; color: white; }
</style>
