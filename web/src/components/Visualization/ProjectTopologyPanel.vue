<template>
  <section class="workspace-panel topology-panel" aria-labelledby="topology-heading" :aria-busy="loading">
    <div class="topology-heading">
      <div>
        <h2 id="topology-heading">Project topology</h2>
        <p v-if="projects.length">
          {{ projectCountLabel }} · {{ connectionCount }} {{ connectionCount === 1 ? 'connection' : 'connections' }}
          <span v-if="includesDrafts"> · {{ selectedProjectId ? 'Draft topology' : 'Includes drafts' }}</span>
        </p>
      </div>
      <select v-if="projects.length > 1" v-model="selectedProjectId" class="topology-filter" aria-label="Filter projects">
        <option value="">All projects</option>
        <option v-for="project in projects" :key="project.id" :value="project.id">{{ project.id }}</option>
      </select>
    </div>

    <ProjectConnectionMap v-if="connectionCount" :graphs="visibleGraphs" />
    <p v-else class="topology-message">{{ emptyMessage }}</p>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { parseProjectGraph } from '../../utils/projectGraph'
import ProjectConnectionMap from './ProjectConnectionMap.vue'

const props = defineProps({
  projects: { type: Array, required: true },
  projectTraffic: { type: Object, required: true },
  loading: Boolean,
  loaded: Boolean
})

const selectedProjectId = ref('')
watch(() => props.projects, projects => {
  if (!projects.some(project => project.id === selectedProjectId.value)) selectedProjectId.value = ''
})

const projectGraphs = computed(() => new Map(props.projects.map(project => [
  project.id, {
    ...parseProjectGraph(project.applied_raw ?? project.raw),
    id: project.id,
    running: project.status === 'running',
    draft: project.hasTemp && project.applied_raw == null
  }
])))
const visibleGraphs = computed(() => {
  const selected = projectGraphs.value.get(selectedProjectId.value)
  const graphs = selected ? [selected] : [...projectGraphs.value.values()]
  return graphs.map(graph => ({ ...graph, inputCount: props.projectTraffic[graph.id]?.input ?? 0 }))
})
const connectionCount = computed(() => new Set(
  visibleGraphs.value.flatMap(graph => graph.edges.map(edge => edge.id))
).size)
const includesDrafts = computed(() => visibleGraphs.value.some(graph => graph.draft && graph.edges.length))
const projectCountLabel = computed(() => selectedProjectId.value
  ? `1 of ${props.projects.length} projects`
  : `${props.projects.length} ${props.projects.length === 1 ? 'project' : 'projects'}`
)
const emptyMessage = computed(() => {
  if (props.loading) return 'Loading topology…'
  if (!props.loaded) return 'Project topology is unavailable.'
  if (!props.projects.length) return 'No projects yet.'
  return visibleGraphs.value.some(graph => graph.incomplete) ? 'Topology could not be read.' : 'No connections defined.'
})
</script>

<style scoped>
.topology-panel { overflow: hidden; }

.topology-heading {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
  padding: 11px 18px;
  border-bottom: 1px solid var(--workspace-line);
}

.topology-heading h2 {
  font-size: .98rem;
  font-weight: 650;
  letter-spacing: -.015em;
}

.topology-heading p {
  color: var(--workspace-muted);
  font-size: .75rem;
  font-variant-numeric: tabular-nums;
}

.topology-filter {
  width: min(100%, 178px);
  min-height: 28px;
  padding: 3px 7px;
  border: 1px solid var(--workspace-line);
  border-radius: 6px;
  background: var(--workspace-surface);
  color: var(--workspace-ink);
  font-size: .75rem;
}

.topology-message {
  margin: 0;
  padding: 12px 18px;
  font-size: .79rem;
  color: var(--workspace-muted);
}

@media (pointer: coarse) {
  .topology-filter { min-height: 44px; font-size: 1rem; }
}
</style>
