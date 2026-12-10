<template>
  <WorkspaceDialog
    :title="request.title"
    :tone="request.tone"
    size="sm"
    @close="$emit('decision', false)"
  >
    <p class="confirmation-message">{{ request.message }}</p>
    <template #actions>
      <button type="button" class="btn btn-secondary btn-sm" autofocus @click="$emit('decision', false)">
        {{ request.cancelLabel || 'Cancel' }}
      </button>
      <button
        type="button"
        class="btn btn-sm"
        :class="request.tone === 'danger' ? 'btn-danger' : 'btn-warning'"
        @click="$emit('decision', true)"
      >
        {{ request.confirmLabel }}
      </button>
    </template>
  </WorkspaceDialog>
</template>

<script setup>
import WorkspaceDialog from './WorkspaceDialog.vue'

defineProps({ request: { type: Object, required: true } })
defineEmits(['decision'])
</script>

<style scoped>
.confirmation-message {
  color: var(--workspace-muted);
  white-space: pre-line;
  overflow-wrap: anywhere;
}
</style>
