<template>
  <figure v-if="network.nodes.length" class="constellation">
    <svg
      ref="canvas"
      class="constellation-canvas"
      role="group"
      aria-label="Project connection map"
      :viewBox="`0 0 ${width} ${height}`"
      :style="{ height: `${height}px` }"
    >
      <defs>
        <marker :id="arrowId" markerWidth="7" markerHeight="7" refX="5" refY="3.5" orient="auto">
          <path class="constellation-arrow" d="M1 1 L5 3.5 L1 6" />
        </marker>
      </defs>
      <g class="constellation-orbit" :class="{ 'orbit-paused': paused }">
        <path
          v-for="edge in layout.edges"
          :key="edge.id"
          :d="edge.path"
          class="constellation-edge"
          :class="{ 'is-related': related.edges.has(edge.id), 'is-muted': activeNode && !related.edges.has(edge.id) }"
          :marker-end="related.edges.has(edge.id) ? `url(#${arrowId})` : undefined"
        />
        <RouterLink v-for="node in layout.nodes" :key="node.id" :to="node.route" custom v-slot="{ href, navigate }">
          <a
            :href="href"
            class="constellation-node"
            :data-kind="node.type"
            :class="{ 'is-related': related.nodes.has(node.id), 'is-muted': activeNode && !related.nodes.has(node.id) }"
            :aria-label="node.name"
            :transform="`translate(${node.x} ${node.y})`"
            @click="navigate"
            @mouseenter="hoveredNode = node.id"
            @mouseleave="hoveredNode = null"
            @focus="focusedNode = node.id"
            @blur="focusedNode = null"
          >
            <title>{{ node.name }}</title>
            <circle :r="node.hitRadius" class="node-hit" />
            <circle r="7" class="node-halo" />
            <circle :r="Math.min(3.3, node.hitRadius)" class="node-dot" />
            <text
              v-if="node.labelPlacement || activeNode === node.id"
              :x="node.labelPlacement?.x"
              :y="node.labelPlacement?.y ?? 15"
              :text-anchor="node.labelPlacement?.anchor || 'middle'"
              :class="{ 'unplaced-label': !node.labelPlacement }"
            >{{ node.label }}</text>
          </a>
        </RouterLink>
      </g>
    </svg>
    <figcaption class="constellation-caption">
      <ul aria-label="Component types">
        <li v-for="(kind, type) in kinds" :key="type" :data-kind="type">
          <span aria-hidden="true"></span>{{ kind.label }}
        </li>
      </ul>
      <button class="constellation-motion" type="button" @click="paused = !paused">
        {{ paused ? 'Resume motion' : 'Pause motion' }}
      </button>
    </figcaption>
  </figure>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue'
import dagre from 'dagre'

const props = defineProps({ graphs: { type: Array, required: true } })
const kinds = {
  INPUT: { label: 'Input', route: 'InputDetail' },
  RULESET: { label: 'Ruleset', route: 'RulesetDetail' },
  AGENT: { label: 'Agent', route: 'AgentDetail' },
  OUTPUT: { label: 'Output', route: 'OutputDetail' }
}

const arrowId = `${useId()}-orbit-arrow`
const canvas = ref(null)
const width = ref(800)
const height = computed(() => width.value < 480 ? 166 : 190)
const paused = ref(false)
const hoveredNode = ref(null)
const focusedNode = ref(null)

watch(canvas, (element, _, onCleanup) => {
  if (!element) return
  const observer = new ResizeObserver(([entry]) => {
    if (entry.contentRect.width > 0) width.value = Math.round(entry.contentRect.width)
  })
  observer.observe(element)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

const network = computed(() => {
  const nodes = new Map()
  const edges = new Map()

  for (const graph of props.graphs) {
    for (const node of graph.nodes) nodes.set(node.id, node)
    for (const edge of graph.edges) edges.set(edge.id, edge)
  }

  return { nodes: [...nodes.values()], edges: [...edges.values()] }
})

const activeNode = computed(() => {
  const id = hoveredNode.value || focusedNode.value
  return network.value.nodes.some(node => node.id === id) ? id : null
})

const rankedGraph = computed(() => {
  const graph = new dagre.graphlib.Graph()
  graph.setGraph({ rankdir: 'LR', ranksep: 80, nodesep: 28 })
  graph.setDefaultEdgeLabel(() => ({}))

  for (const node of network.value.nodes) graph.setNode(node.id, { width: 40, height: 22 })
  for (const edge of network.value.edges) graph.setEdge(edge.source, edge.target)
  dagre.layout(graph)
  return graph
})

const layout = computed(() => {
  const graph = rankedGraph.value
  const { width: flowWidth, height: flowHeight } = graph.graph()
  const canvasWidth = width.value
  const canvasHeight = height.value
  const scaleX = Math.min(2, canvasWidth * .86 / flowWidth)
  const scaleY = Math.min(1.15, (canvasHeight - 64) / flowHeight)
  const project = ({ x, y }) => {
    const centerX = (x - flowWidth / 2) * scaleX
    return {
      x: centerX + canvasWidth / 2,
      y: (y - flowHeight / 2) * scaleY + canvasHeight / 2 - 4 + 9 * Math.sin(centerX / 95)
    }
  }

  const positionedNodes = network.value.nodes.map(node => ({ ...node, ...project(graph.node(node.id)) }))
  const occupiedLabels = []
  const nodes = positionedNodes.map(node => {
    const { x, y } = node
    const hitRadius = positionedNodes.reduce((radius, other) => {
      if (other.id === node.id) return radius
      return Math.min(radius, Math.hypot(other.x - x, other.y - y) / 2)
    }, 12)
    const labelLimit = canvasWidth < 480 ? 14 : 23
    const label = node.name.length > labelLimit ? `${node.name.slice(0, labelLimit - 1)}…` : node.name
    const halfLabel = label.length * 3
    const choices = [
      { x: 0, y: 15, anchor: 'middle' },
      { x: 0, y: -9, anchor: 'middle' },
      { x: 9, y: 3, anchor: 'start' },
      { x: -9, y: 3, anchor: 'end' }
    ]
    const labelPlacement = choices.find(placement => {
      const center = x + placement.x + (placement.anchor === 'middle' ? 0 : Math.sign(placement.x) * halfLabel)
      const baseline = y + placement.y
      const overlapsLabel = occupiedLabels.some(other => Math.abs(other.baseline - baseline) < 13 && Math.abs(other.center - center) < other.halfLabel + halfLabel + 6)
      const overlapsNode = positionedNodes.some(other =>
        other.id !== node.id && other.y > baseline - 13 && other.y < baseline + 5 && Math.abs(other.x - center) < halfLabel + 6
      )
      if (overlapsLabel || overlapsNode || center - halfLabel < 6 || center + halfLabel > canvasWidth - 6) return false
      occupiedLabels.push({ center, baseline, halfLabel })
      return true
    })
    return { ...node, hitRadius, label, labelPlacement, route: { name: kinds[node.type].route, params: { id: node.name } } }
  })
  const edges = network.value.edges.map(edge => {
    const { points } = graph.edge(edge.source, edge.target)
    const positions = [graph.node(edge.source), ...points.slice(1, -1), graph.node(edge.target)].map(project)
    const end = positions.at(-1)
    const beforeEnd = positions.at(-2)
    const distance = Math.hypot(end.x - beforeEnd.x, end.y - beforeEnd.y)
    if (distance > 5) {
      end.x -= 5 * (end.x - beforeEnd.x) / distance
      end.y -= 5 * (end.y - beforeEnd.y) / distance
    }
    return { ...edge, path: `M ${positions.map(({ x, y }) => `${x.toFixed(1)} ${y.toFixed(1)}`).join(' L ')}` }
  })

  return { nodes, edges }
})

const related = computed(() => {
  const nodes = new Set()
  const edges = new Set()
  if (activeNode.value) {
    nodes.add(activeNode.value)
    for (const edge of network.value.edges) {
      if (edge.source !== activeNode.value && edge.target !== activeNode.value) continue
      nodes.add(edge.source)
      nodes.add(edge.target)
      edges.add(edge.id)
    }
  }
  return { nodes, edges }
})
</script>

<style scoped>
.constellation {
  margin: 0;
  background:
    radial-gradient(ellipse at 50% 48%, rgb(215 229 249 / 48%), transparent 69%),
    repeating-linear-gradient(90deg, #e8eef7 0 1px, transparent 1px 42px),
    #f8fafd;
}

.constellation-canvas {
  display: block;
  width: 100%;
  overflow: hidden;
}

.constellation-orbit {
  transform-origin: 50% 50%;
  animation: constellation-orbit 52s ease-in-out infinite;
}

@keyframes constellation-orbit {
  0%, 100% { transform: rotate(-2.7deg) scaleX(.96); }
  50% { transform: rotate(2.7deg) scaleX(1.02); }
}

.constellation-canvas:hover .constellation-orbit,
.constellation-canvas:focus-within .constellation-orbit,
.constellation-orbit.orbit-paused {
  animation-play-state: paused;
}

.constellation-edge, .constellation-arrow {
  fill: none;
  stroke: #869ebd;
  stroke-width: 1;
  stroke-linecap: round;
  stroke-linejoin: round;
  vector-effect: non-scaling-stroke;
}

.constellation-edge.is-related, .constellation-arrow { stroke: #356bb4; stroke-width: 1.7; }
.constellation-edge.is-muted { opacity: .25; }

.constellation { --node-color: #536f94; }
.constellation [data-kind="INPUT"] { --node-color: #188276; }
.constellation [data-kind="RULESET"] { --node-color: #446db4; }
.constellation [data-kind="AGENT"] { --node-color: #8059b2; }

.node-hit { fill: transparent; }
.node-dot, .node-halo, .unplaced-label { pointer-events: none; }
.node-halo { fill: var(--node-color); opacity: .12; }
.node-dot { fill: var(--node-color); stroke: #fff; stroke-width: 1; }
.constellation-node text {
  fill: #334864;
  stroke: #f8fafd;
  stroke-width: 2.4px;
  paint-order: stroke;
  font-size: 10px;
  font-weight: 600;
}

.constellation-node.is-related .node-halo { opacity: .24; }
.constellation-node.is-muted { opacity: .38; }
.constellation-node:focus-visible .node-halo { opacity: 1; fill: none; stroke: #356bb4; }

.constellation-caption {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 14px;
  padding: 0 16px 9px;
  color: var(--workspace-muted);
  font-size: .72rem;
}

.constellation-caption ul {
  display: flex;
  flex-wrap: wrap;
  gap: 5px 13px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.constellation-caption li { display: flex; align-items: center; gap: 5px; }
.constellation-caption li span { width: 6px; height: 6px; border-radius: 50%; background: var(--node-color); }

.constellation-motion {
  min-height: 24px;
  padding: 0 6px;
  border-radius: 4px;
}

.constellation-motion:hover { color: var(--workspace-link); background: #eaf1fb; }

@media (prefers-reduced-motion: reduce) {
  .constellation-orbit { animation: none; }
  .constellation-motion { display: none; }
}

@media (pointer: coarse) {
  .constellation-motion { min-height: 44px; }
}
</style>
