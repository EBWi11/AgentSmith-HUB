<script setup>
import { computed } from 'vue'

const props = defineProps({
  result: { type: Object, required: true },
  open: Boolean
})
defineEmits(['show', 'dismiss', 'locate'])

const groups = computed(() => [
  { label: 'Errors', items: props.result.errors, color: 'text-red-700' },
  { label: 'Warnings', items: props.result.warnings, color: 'text-amber-800' }
].filter(group => group.items.length))
</script>

<template>
  <aside v-if="groups.length" class="absolute top-4 right-4 z-50 max-w-lg max-h-[45%] overflow-auto rounded-xl border border-gray-200 bg-white shadow-lg text-xs" aria-label="Verification results">
    <button v-if="!open" type="button" class="px-3 py-2 font-semibold" :class="groups[0].color" @click="$emit('show')">
      {{ groups.map(g => g.label + ' (' + g.items.length + ')').join(' · ') }}
    </button>
    <template v-else>
      <button type="button" class="float-right px-3 py-2 text-base text-gray-600 hover:text-gray-900" aria-label="Collapse verification results" @click="$emit('dismiss')">×</button>
      <section v-for="group in groups" :key="group.label" class="p-3" :class="group.color">
        <h3 class="font-semibold mb-2">{{ group.label }} ({{ group.items.length }})</h3>
        <ul class="divide-y divide-gray-100">
          <li v-for="(issue, i) in group.items" :key="i" class="py-2 break-words">
            <button v-if="issue.line > 0" type="button" class="font-semibold hover:underline" @click="$emit('locate', issue)">
              Line {{ issue.line }}<template v-if="issue.column">, column {{ issue.column }}</template>
            </button>
            <span v-if="issue.path" class="block text-gray-600 font-mono">{{ issue.path }}<template v-if="issue.field"> · {{ issue.field }}</template></span>
            <div class="whitespace-pre-wrap">{{ issue.message }}</div>
            <div v-if="issue.detail && issue.detail !== issue.message" class="mt-1 text-gray-600 whitespace-pre-wrap">{{ issue.detail }}</div>
          </li>
        </ul>
      </section>
    </template>
  </aside>
</template>
