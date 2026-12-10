<template>
  <ul class="cluster-node-list">
    <li v-for="node in nodes" :key="node.id">
      <button
        class="node-address"
        type="button"
        :title="`Copy address: ${getNodeAddress(node)}`"
        :aria-label="`Copy address ${getNodeAddress(node)}`"
        @click="copyIP(getNodeAddress(node))"
      >
        {{ getNodeAddress(node) }}
      </button>
      <span class="node-role" :title="node.version">{{ node.isLeader ? 'Leader' : 'Follower' }}</span>
      <span class="node-state" :data-tone="nodeStatus(node).tone">{{ nodeStatus(node).label }}</span>
    </li>
  </ul>
</template>

<script setup>
import { inject } from 'vue'

const props = defineProps({
  nodes: {
    type: Array,
    default: () => []
  },
  leaderVersion: {
    type: String,
    default: ''
  }
})

const message = inject('$message')

function getNodeAddress(node) {
  return node.address || node.id || ''
}

function nodeStatus(node) {
  if (!node.isHealthy) return { label: 'Inactive', tone: 'error' }
  const hasVersion = node.version && !['unknown', 'follower'].includes(node.version)
  if (!hasVersion) return { label: 'Version unknown', tone: 'unknown' }
  if (!node.isLeader && props.leaderVersion && props.leaderVersion !== 'unknown' && node.version !== props.leaderVersion) {
    return { label: 'Version mismatch', tone: 'warning' }
  }
  return { label: 'Active', tone: 'running' }
}

function copyTextFallback(text) {
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.left = '-9999px'
  textarea.style.top = '0'
  document.body.appendChild(textarea)
  textarea.select()

  try {
    return document.execCommand('copy')
  } finally {
    document.body.removeChild(textarea)
  }
}

async function copyIP(ip) {
  if (!ip) {
    message?.error('No IP available to copy')
    return
  }

  try {
    if (navigator.clipboard?.writeText && window.isSecureContext) {
      await navigator.clipboard.writeText(ip)
    } else if (!copyTextFallback(ip)) {
      throw new Error('Fallback copy command failed')
    }
    message?.success('IP copied to clipboard!')
  } catch (err) {
    try {
      if (copyTextFallback(ip)) {
        message?.success('IP copied to clipboard!')
        return
      }
    } catch (fallbackErr) {
      console.error('Failed to copy IP:', fallbackErr)
    }
    console.error('Failed to copy IP:', err)
    message?.error('Failed to copy IP')
  }
}
</script>

<style scoped>
.cluster-node-list {
  max-height: 12rem;
  overflow-y: auto;
  padding: 0 18px 10px;
}

.cluster-node-list li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: baseline;
  column-gap: 12px;
  padding: 8px 0;
  border-top: 1px solid var(--workspace-line);
}

.node-address {
  min-width: 0;
  justify-self: start;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--workspace-link);
  font-size: 0.8rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.node-address:hover {
  text-decoration: underline;
}

.node-role,
.node-state {
  color: var(--workspace-muted);
  font-size: 0.72rem;
}

.node-role {
  text-align: right;
}

.node-state[data-tone='running'] { color: #176047; }
.node-state[data-tone='warning'] { color: #8b530c; }
.node-state[data-tone='error'] { color: #a42b41; }
</style>
