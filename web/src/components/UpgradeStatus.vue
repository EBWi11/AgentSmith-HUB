<template>
  <button type="button" class="version" :class="{ available: state?.available || running }"
          @click="showUpdates">
    {{ !state && error ? 'Version unavailable' : versionLabel(state) }}
  </button>
  <WorkspaceDialog v-if="open" title="HUB updates" size="sm" @close="open = false">
    <div class="updates">
      <div class="row">
        <strong>Installed {{ state?.self.version || '—' }}</strong>
        <a v-if="state?.latest" :href="'https://github.com/EBWi11/AgentSmith-HUB/releases/tag/' + state.latest"
           target="_blank" rel="noopener noreferrer">Release {{ state.latest }} ↗</a>
      </div>
      <p v-if="error || state?.error" role="alert" class="warning">{{ error || state.error }}</p>
      <p v-if="state?.job" role="status" :class="{ warning: state.job.status === 'failed' }">
        {{ state.job.target }} · {{ state.job.message }}
      </p>
      <p v-if="running">The dashboard may briefly disconnect while the leader restarts. You can close this dialog.</p>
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
        <p v-else-if="state.self.version === state.latest">This node is up to date.</p>
      </template>
      <RouterLink :to="{ name: 'OperationsHistory', query: { operation_type: 'upgrade' } }" @click="open = false">Upgrade history →</RouterLink>
    </div>
    <template #actions>
      <button type="button" class="workspace-button" :disabled="busy" @click="check(true)">Check again</button>
      <button v-if="targets.length" type="button" class="workspace-button install" :disabled="busy || blocked || !!error"
              @click="start">Upgrade {{ targets.length }} {{ targets.length === 1 ? 'node' : 'nodes' }}</button>
    </template>
  </WorkspaceDialog>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { hubApi } from '../api'
import { upgradeTargets, versionLabel } from '../utils/upgrade'
import WorkspaceDialog from './WorkspaceDialog.vue'

const state = ref(null)
const busy = ref(false)
const open = ref(false)
const error = ref('')
const scope = ref('cluster')
const running = computed(() => state.value?.job?.status === 'running')
const targets = computed(() => upgradeTargets(state.value, scope.value))
const blocked = computed(() => targets.value.some(node => node.block || !node.version))
let timer
let disposed = false

function showUpdates() {
  open.value = true
  // Refresh cluster membership even when the release metadata is cached.
  if (!running.value) check()
}

function schedule() {
  clearTimeout(timer)
  if (!disposed) timer = setTimeout(() => check(), running.value ? 3000 : 15 * 60 * 1000)
}

async function check(refresh = false) {
  if (busy.value) return
  busy.value = true
  try {
    const next = await hubApi.getUpgradeStatus(refresh)
    if (running.value && state.value.self.version !== next.self.version && !disposed) {
      window.location.reload()
      return
    }
    state.value = next
    error.value = ''
  } catch {
    error.value = running.value ? 'Waiting for the leader to reconnect…' : 'Version check unavailable. Try again.'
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
.updates select { border: 1px solid var(--workspace-line); padding: 5px 8px; border-radius: 7px; }
.updates .warning { color: #b43127; }
.workspace-button.install { background: #245ac3; border-color: #245ac3; color: white; }
</style>
