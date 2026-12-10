<template>
  <router-view />
  <Toast ref="toast" />
</template>

<script setup>
import { ref, onMounted, provide } from 'vue'
import Toast from './components/Toast.vue'

const toast = ref(null)

// Provide global toast service
provide('$message', {
  success: (message) => toast.value?.show(message),
  error: (message) => toast.value?.show(message, 'error'),
  warning: (message) => toast.value?.show(message, 'warning'),
  info: (message) => toast.value?.show(message, 'info')
})

onMounted(() => {
  // Keep global variable for compatibility
  window.$toast = toast.value
})
</script>

<style>
/* Using local fonts to avoid network timeouts */
@import url('./assets/fonts/inter-local.css');
html {
  font-family: var(--workspace-font);
  background-color: var(--workspace-bg);
  height: 100%;
}

body, #app {
  margin: 0;
  height: 100%;
  overflow: hidden;
  background-color: var(--workspace-bg);
}

</style> 