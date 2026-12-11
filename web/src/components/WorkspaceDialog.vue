<template>
  <Teleport to="body">
    <dialog
      ref="dialog"
      class="workspace-dialog"
      :class="`workspace-dialog--${size}`"
      :aria-labelledby="titleId"
      :data-tone="tone"
      @cancel.prevent="$emit('close')"
      @keydown="$emit('keydown', $event)"
    >
      <div class="dialog-frame">
        <header class="dialog-heading">
          <h2 :id="titleId"><slot name="title">{{ title }}</slot></h2>
          <button type="button" class="dialog-close" aria-label="Close dialog" @click="$emit('close')">
            <span aria-hidden="true"></span>
          </button>
        </header>
        <div class="dialog-body">
          <slot />
        </div>
        <footer v-if="$slots.actions" class="dialog-actions">
          <slot name="actions" />
        </footer>
      </div>
    </dialog>
  </Teleport>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'

defineProps({
  title: { type: String, default: '' },
  size: { type: String, default: 'md' },
  tone: { type: String, default: 'default' }
})
defineEmits(['close', 'keydown'])

const dialog = ref(null)
const titleId = useId()

onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>

<style scoped>
.workspace-dialog {
  position: fixed;
  inset: 0;
  width: min(calc(100% - 32px), var(--dialog-width, 680px));
  max-width: none;
  max-height: min(calc(100dvh - 32px), 880px);
  margin: auto;
  padding: 0;
  color: var(--workspace-ink);
  background: var(--workspace-surface);
  border: 1px solid var(--workspace-line);
  border-radius: 16px;
  box-shadow: 0 24px 60px rgb(15 28 48 / 24%);
  overflow: auto;
}

.workspace-dialog::backdrop {
  background: rgb(15 27 45 / 52%);
}

.workspace-dialog--sm { --dialog-width: 440px; }
.workspace-dialog--lg { --dialog-width: 920px; }
.workspace-dialog--xl { --dialog-width: 1160px; }

.dialog-heading,
.dialog-actions {
  position: sticky;
  z-index: 2;
  display: flex;
  padding: 12px clamp(14px, 2.6vw, 24px);
  background: var(--workspace-surface);
}

.dialog-heading {
  top: 0;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--workspace-line);
}

.dialog-heading h2 {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 1.14rem;
  font-weight: 700;
  line-height: 1.35;
  letter-spacing: -.025em;
}

.workspace-dialog[data-tone="danger"] .dialog-heading h2 { color: var(--workspace-danger); }
.workspace-dialog[data-tone="warning"] .dialog-heading h2 { color: var(--workspace-warning); }

.dialog-body {
  padding: 16px clamp(14px, 2.6vw, 24px);
  font-size: .88rem;
}

.dialog-actions {
  bottom: 0;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  border-top: 1px solid var(--workspace-line);
}

.dialog-close {
  position: relative;
  width: 32px;
  height: 32px;
  flex: 0 0 32px;
  border-radius: 8px;
  color: var(--workspace-muted);
}

.dialog-close:hover { background: var(--workspace-subtle); color: var(--workspace-ink); }

.dialog-close span::before,
.dialog-close span::after {
  content: "";
  position: absolute;
  inset: 50% auto auto 50%;
  width: 13px;
  height: 1.5px;
  border-radius: 1px;
  background: currentColor;
  transform: translate(-50%, -50%) rotate(45deg);
}

.dialog-close span::after { transform: translate(-50%, -50%) rotate(-45deg); }

@media (max-width: 560px) {
  .workspace-dialog {
    width: calc(100% - 20px);
    max-height: calc(100dvh - 20px);
    border-radius: 12px;
  }
}
</style>
