<template>
  <WorkspaceDialog title="Sample Data" size="xl" @close="$emit('close')" @keydown="handleShortcut">
    <div class="sample-heading">
      <div class="sample-component">
        <span>{{ componentLabels[type] ?? type }}</span>
        <strong>{{ componentId }}</strong>
      </div>
      <span v-if="!loading && !error && groups.length" class="sample-caption">
        {{ totalSamples }} {{ totalSamples === 1 ? 'sample' : 'samples' }}
      </span>
    </div>

    <div v-if="loading" class="workspace-empty" role="status">Loading sample data…</div>
    <div v-else-if="error" class="sample-state" role="alert">
      <p>{{ error }}</p>
      <button type="button" class="workspace-button" @click="loadSamples">Retry</button>
    </div>
    <div v-else-if="!currentSample" class="workspace-empty" role="status">
      {{ notice || 'No samples captured for this component yet.' }}
    </div>
    <div v-else class="sample-browser">
      <aside class="sample-sidebar" aria-label="Sample browser">
        <div class="sample-flow">
          <label v-if="groups.length > 1" :for="flowId">Flow</label>
          <span v-else class="sample-field-label">Flow</span>
          <select v-if="groups.length > 1" :id="flowId" v-model="groupKey" :title="group.label">
            <option v-for="flow in groups" :key="flow.key" :value="flow.key">{{ flow.label }}</option>
          </select>
          <span v-else class="sample-flow-name" :title="group.label">{{ group.label }}</span>
        </div>

        <ul class="sample-list" aria-label="Samples in this flow">
          <li v-for="(sample, index) in group.samples" :key="index">
            <button
              type="button"
              class="sample-list-item"
              :aria-pressed="index === sampleIndex"
              @click="sampleIndex = index"
            >
              <span>Sample {{ index + 1 }}</span>
              <time v-if="sample.dateLabel" :datetime="sample.timestamp">{{ sample.dateLabel }}</time>
            </button>
          </li>
        </ul>

        <div class="sample-picker">
          <label :for="sampleId">Sample</label>
          <select :id="sampleId" v-model="sampleIndex">
            <option v-for="(sample, index) in group.samples" :key="index" :value="index">
              {{ index + 1 }} of {{ group.samples.length }}{{ sample.dateLabel ? ' · ' + sample.dateLabel : '' }}
            </option>
          </select>
        </div>
      </aside>

      <section class="sample-detail" aria-label="Selected sample">
        <div class="sample-toolbar">
          <div class="sample-position">
            <strong>Sample {{ sampleIndex + 1 }} of {{ group.samples.length }}</strong>
            <time v-if="currentSample.dateLabel" :datetime="currentSample.timestamp">{{ currentSample.dateLabel }}</time>
          </div>
          <div class="sample-actions">
            <button type="button" class="workspace-button" :title="shortcut + 'A'" @click="viewer?.selectAll()">
              Select all <kbd>{{ shortcut }}A</kbd>
            </button>
            <button type="button" class="workspace-button sample-copy" aria-label="Copy sample" @click="copySample">
              {{ copyStatus || 'Copy' }}
            </button>
            <span class="sr-only" role="status">{{ copyStatus }}</span>
          </div>
        </div>
        <JsonViewer :key="groupKey + ':' + sampleIndex" ref="viewer" :value="currentSample.data" />
      </section>
    </div>
  </WorkspaceDialog>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { hubApi } from '../api'
import { copyToClipboard } from '../utils/common'
import JsonViewer from './JsonViewer.vue'
import WorkspaceDialog from './WorkspaceDialog.vue'

const props = defineProps({
  type: { type: String, required: true },
  componentId: { type: String, required: true },
  sequences: { type: Array, default: () => [] }
})
defineEmits(['close'])

const componentLabels = { input: 'Input', output: 'Output', ruleset: 'Ruleset', agent: 'Agent' }
const shortcut = /^mac|^iphone|^ipad/i.test(navigator.platform) ? '⌘' : 'Ctrl+'
const flowId = useId()
const sampleId = useId()
const viewer = ref(null)
const loading = ref(true)
const error = ref('')
const notice = ref('')
const copyStatus = ref('')
const groups = shallowRef([])
const groupKey = ref('')
const sampleIndex = ref(0)
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })
const group = computed(() => groups.value.find(flow => flow.key === groupKey.value))
const currentSample = computed(() => group.value?.samples[sampleIndex.value])
const totalSamples = computed(() => groups.value.reduce((sum, flow) => sum + flow.samples.length, 0))
let requestVersion = 0

watch(groupKey, () => { sampleIndex.value = 0 }, { flush: 'sync' })
watch(currentSample, () => { copyStatus.value = '' })

async function loadSamples() {
  const version = ++requestVersion
  loading.value = true
  error.value = ''
  notice.value = ''
  try {
    const { type, componentId, sequences } = props
    const response = await hubApi.getSamplerData(type, type + '.' + componentId, componentId)
    if (version !== requestVersion) return
    notice.value = response?.message || ''
    const allowed = new Set(sequences.map(sequence => sequence.toLowerCase()))
    groups.value = Object.entries(response?.[type] ?? {})
      .filter(([key, samples]) => Array.isArray(samples) && samples.length && (!allowed.size || allowed.has(key.toLowerCase())))
      .map(([key, samples]) => ({
        key,
        label: samples[0]?.project_node_sequence || key,
        samples: samples.map(sample => {
          const timestamp = sample?.timestamp
          const time = timestamp ? Date.parse(timestamp) : NaN
          return {
            timestamp,
            time,
            dateLabel: Number.isFinite(time) ? dateFormat.format(time) : '',
            data: sample != null && Object.hasOwn(sample, 'data') ? sample.data : sample
          }
        }).sort((a, b) => (b.time || 0) - (a.time || 0))
      })).sort((a, b) => a.label.localeCompare(b.label))
    groupKey.value = groups.value[0]?.key ?? ''
    sampleIndex.value = 0
  } catch (err) {
    if (version === requestVersion) error.value = err.message || 'Unable to load sample data.'
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

function handleShortcut(event) {
  if (!viewer.value || event.defaultPrevented || !(event.metaKey || event.ctrlKey) ||
      event.altKey || event.key.toLowerCase() !== 'a' ||
      event.target.closest?.('input, textarea, [contenteditable]')) return
  event.preventDefault()
  viewer.value.selectAll()
}

async function copySample() {
  const selected = currentSample.value
  const copied = await copyToClipboard(viewer.value.getText())
  if (selected === currentSample.value) copyStatus.value = copied ? 'Copied' : 'Copy failed'
}

onMounted(loadSamples)
onBeforeUnmount(() => { requestVersion++ })
</script>

<style scoped>
.sample-heading,
.sample-toolbar,
.sample-actions {
  display: flex;
  align-items: center;
  gap: 8px 12px;
  flex-wrap: wrap;
}

.sample-heading {
  justify-content: space-between;
  padding: 0 0 13px;
}

.sample-component { display: flex; flex-wrap: wrap; gap: 4px 8px; min-width: 0; }
.sample-component span, .sample-caption { color: var(--workspace-muted); font-size: .8rem; }
.sample-component strong { color: var(--workspace-ink); overflow-wrap: anywhere; }

.sample-browser {
  display: grid;
  grid-template-columns: minmax(170px, 25%) minmax(0, 1fr);
  align-items: stretch;
  border: 1px solid var(--workspace-line);
  border-radius: 12px;
  overflow: hidden;
}

.sample-sidebar { min-width: 0; background: var(--workspace-subtle); border-inline-end: 1px solid var(--workspace-line); }
.sample-flow, .sample-picker { display: grid; gap: 6px; padding: 12px; }
.sample-flow label, .sample-field-label, .sample-picker label { font-size: .74rem; font-weight: 600; color: var(--workspace-muted); }
.sample-flow select, .sample-picker select {
  min-width: 0;
  width: 100%;
  min-height: 32px;
  padding: 4px 8px;
  border: 1px solid var(--workspace-line);
  border-radius: 7px;
  background: var(--workspace-surface);
  font-size: .8rem;
}
.sample-flow-name { font-size: .77rem; color: var(--workspace-ink); overflow-wrap: anywhere; }
.sample-list { display: grid; gap: 4px; max-height: clamp(180px, 50dvh, 520px); overflow: auto; padding: 0 8px 8px; }
.sample-list-item {
  display: grid;
  gap: 2px;
  width: 100%;
  border: 1px solid transparent;
  border-radius: 7px;
  padding: 7px 9px;
  font-size: .82rem;
  text-align: start;
}
.sample-list-item:hover { background: var(--workspace-surface); }
.sample-list-item[aria-pressed="true"] {
  border-color: #c8d9f3;
  background: #e9f1fe;
  color: var(--workspace-link);
  font-weight: 650;
}
.sample-list-item time, .sample-position time { color: var(--workspace-muted); font-size: .73rem; font-weight: 400; }
.sample-picker { display: none; }
.sample-detail { min-width: 0; background: var(--workspace-surface); }
.sample-toolbar {
  justify-content: space-between;
  padding: 10px 12px;
  border-bottom: 1px solid var(--workspace-line);
}
.sample-position { display: grid; gap: 2px; font-size: .86rem; }
.sample-actions { gap: 5px; }
.sample-actions kbd {
  margin-inline-start: 5px;
  padding: 1px 4px;
  border: 1px solid var(--workspace-line);
  border-radius: 4px;
  color: var(--workspace-muted);
  font: inherit;
  font-size: .68rem;
}
.sample-copy { color: var(--workspace-link); background: #edf3fe; }
.sample-detail :deep(.json-viewer) { border: 0; border-radius: 0; background: var(--workspace-surface); }
.sample-detail :deep(.json-content) {
  min-height: min(32dvh, 200px);
  max-height: clamp(180px, 53dvh, 600px);
  padding: 15px 16px;
  overflow-wrap: anywhere;
}
.sample-state { display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 12px; color: var(--workspace-danger); }

@media (max-width: 690px) {
  .sample-browser { grid-template-columns: minmax(0, 1fr); }
  .sample-sidebar {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    border-inline-end: 0;
    border-bottom: 1px solid var(--workspace-line);
  }
  .sample-list, .sample-actions kbd { display: none; }
  .sample-picker { display: grid; }
  .sample-detail :deep(.json-content) { max-height: clamp(160px, 46dvh, 480px); padding: 10px; }
}
</style>
