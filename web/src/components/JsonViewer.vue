<template>
  <div class="json-viewer" @keydown.capture="handleKeydown">
    <pre
      ref="jsonContentRef"
      class="json-content"
      :class="{ 'json-content--expand': expandVertical }"
      tabindex="0"
      v-html="highlightedJson"
    ></pre>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import Prism from 'prismjs'
import 'prismjs/components/prism-json'
import 'prismjs/themes/prism.css'

const props = defineProps({
  value: {
    type: [String, Object, Array],
    required: true
  },
  height: {
    type: String,
    default: '200px'
  },
  /** When true, drop max-height so parent scroll handles long JSON (e.g. agent logs). */
  expandVertical: {
    type: Boolean,
    default: false
  }
})

const jsonContentRef = ref(null)

function escapeHtml(s) {
  return String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

// Format and highlight JSON using Prism
const highlightedJson = computed(() => {
  let jsonString = ''
  
  if (typeof props.value === 'string') {
    try {
      // Try to parse and reformat
      const parsed = JSON.parse(props.value)
      jsonString = JSON.stringify(parsed, null, 2)
    } catch {
      // Not valid JSON: show escaped plain text (avoid v-html XSS)
      return escapeHtml(props.value)
    }
  } else {
    jsonString = JSON.stringify(props.value, null, 2)
  }
  
  // Use Prism to highlight the JSON
  return Prism.highlight(jsonString, Prism.languages.json, 'json')
})

function handleKeydown(event) {
  const isSelectAll = (event.metaKey || event.ctrlKey) && String(event.key).toLowerCase() === 'a'
  if (!isSelectAll) return

  // Keep Cmd/Ctrl+A scoped to current JSON block.
  event.preventDefault()
  event.stopPropagation()

  const el = jsonContentRef.value
  if (!el) return

  const selection = window.getSelection()
  if (!selection) return
  const range = document.createRange()
  range.selectNodeContents(el)
  selection.removeAllRanges()
  selection.addRange(range)
}
</script>

<style scoped>
.json-viewer {
  border: 1px solid var(--workspace-line);
  border-radius: 9px;
  overflow: hidden;
  background-color: var(--workspace-subtle);
}

.json-content {
  margin: 0;
  padding: 12px;
  font-family: 'JetBrains Mono', Monaco, Menlo, monospace;
  font-size: 12px;
  line-height: 1.4;
  color: var(--workspace-ink);
  white-space: pre-wrap;
  word-wrap: break-word;
  overflow-x: auto;
  background-color: transparent;
  border: none;
  outline: none;
  resize: none;
  width: 100%;
  min-height: 60px;
  max-height: 400px;
  overflow-y: auto;
}

.json-content:focus-visible {
  outline: 2px solid var(--workspace-link);
  outline-offset: -2px;
}

.json-content--expand {
  max-height: none;
  overflow-y: visible;
}

/* Override Prism theme colors for better visibility */
.json-content :deep(.token.property) {
  color: #059669 !important;
  font-weight: 600;
}

.json-content :deep(.token.string) {
  color: #dc2626 !important;
}

.json-content :deep(.token.number) {
  color: #2563eb !important;
  font-weight: 500;
}

.json-content :deep(.token.boolean) {
  color: #7c3aed !important;
  font-weight: 500;
}

.json-content :deep(.token.null) {
  color: #7c3aed !important;
  font-weight: 500;
}

/* Selection styles */
.json-content::selection {
  background-color: #add6ff;
  color: #000000;
}

.json-content::-moz-selection {
  background-color: #add6ff;
  color: #000000;
}
</style> 