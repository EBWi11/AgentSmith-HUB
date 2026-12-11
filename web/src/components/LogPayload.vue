<template>
  <section class="log-payload">
    <div class="log-payload-heading">
      <h4>{{ label }}</h4>
      <button type="button" class="workspace-button" :aria-label="'Copy ' + label.toLowerCase()" @click="copy">
        {{ copied ?? 'Copy' }}
      </button>
    </div>
    <pre tabindex="0" :aria-label="label">{{ text }}</pre>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { copyToClipboard } from '../utils/common'

const props = defineProps({
  label: { type: String, required: true },
  value: { required: true }
})
const copied = ref(null)
const text = computed(() => {
  if (typeof props.value !== 'string') return JSON.stringify(props.value, null, 2)
  try {
    return JSON.stringify(JSON.parse(props.value), null, 2)
  } catch {
    return props.value
  }
})
watch(() => props.value, () => { copied.value = null })
async function copy() {
  copied.value = await copyToClipboard(text.value) ? 'Copied' : 'Copy failed'
}
</script>

<style scoped>
.log-payload { min-width: 0; }

.log-payload-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin: 0 0 6px;
}

.log-payload-heading h4 { font-size: .83rem; font-weight: 650; }

.log-payload pre {
  max-height: 28rem;
  overflow: auto;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  padding: 11px 12px;
  border: 1px solid var(--workspace-line);
  border-radius: 8px;
  background: var(--workspace-subtle);
  color: var(--workspace-ink);
  font-size: .77rem;
  line-height: 1.5;
}
</style>
