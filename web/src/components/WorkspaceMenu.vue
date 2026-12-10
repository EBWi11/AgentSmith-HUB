<template>
  <span ref="placeholder" hidden></span>
  <Teleport to="body">
    <div ref="menu" v-bind="$attrs" class="workspace-menu floating-menu" :style="position" @keydown.esc.stop.prevent="close">
      <slot />
    </div>
  </Teleport>
</template>

<script setup>
import { onMounted, onBeforeUnmount, nextTick, ref } from 'vue'

defineOptions({ inheritAttrs: false })
const props = defineProps({ point: Object })
const emit = defineEmits(['close'])
const placeholder = ref(null)
const menu = ref(null)
const position = ref({ visibility: 'hidden' })
let trigger

function place() {
  const box = menu.value
  if (!box) return
  const anchor = trigger?.getBoundingClientRect() || placeholder.value.parentElement.getBoundingClientRect()
  const rect = box.getBoundingClientRect()
  const zoom = box.offsetWidth ? rect.width / box.offsetWidth : 1
  const viewportWidth = document.documentElement.clientWidth
  const viewportHeight = document.documentElement.clientHeight
  const inset = 8
  const x = props.point?.x ?? anchor.right - rect.width
  const below = props.point?.y ?? anchor.bottom + 4
  const above = (props.point?.y ?? anchor.top - 4) - rect.height
  const top = below + rect.height <= viewportHeight - inset ? below : above

  position.value = {
    left: `${Math.max(inset, Math.min(x, viewportWidth - rect.width - inset)) / zoom}px`,
    top: `${Math.max(inset, Math.min(top, viewportHeight - rect.height - inset)) / zoom}px`
  }
}

function close() {
  emit('close')
  trigger?.focus()
}

onMounted(async () => {
  trigger = placeholder.value.previousElementSibling
  place()
  window.addEventListener('resize', place)
  window.addEventListener('scroll', place, true)
  await nextTick()
  menu.value?.querySelector('a, button')?.focus({ preventScroll: true })
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', place)
  window.removeEventListener('scroll', place, true)
})
</script>

<style scoped>
.floating-menu {
  position: fixed;
  z-index: 70;
  max-width: calc(100vw - 16px);
  max-height: calc(100dvh - 16px);
  overflow: auto;
}

.floating-menu :deep(:is(a, button):focus-visible) {
  outline: 2px solid var(--workspace-link);
  outline-offset: -2px;
}
</style>
