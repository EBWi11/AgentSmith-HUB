<template>
  <button type="button" class="log-row" :aria-expanded="expanded" @click="$emit('toggle')">
    <span class="log-row-primary">
      <strong class="log-row-title">{{ title }}</strong>
      <slot name="description" />
    </span>
    <span class="log-row-context"><slot name="context" /></span>
    <time class="log-row-time" :datetime="timestamp" :title="fullTime">{{ time }}</time>
    <span class="log-row-result"><slot name="result" /></span>
    <span class="log-row-chevron" aria-hidden="true"></span>
  </button>
</template>

<script setup>
defineProps({
  title: { type: String, required: true },
  timestamp: { type: String, default: '' },
  time: { type: String, default: '—' },
  fullTime: { type: String, default: '' },
  expanded: Boolean
})

defineEmits(['toggle'])
</script>
