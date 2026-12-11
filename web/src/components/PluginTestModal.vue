<template>
  <WorkspaceDialog v-if="showModal" size="lg" @close="closeModal">
    <template #title>Test Plugin: {{ pluginId }}</template>
    <div>
      <!-- Plugin Arguments Input -->
      <div class="mb-6">
        <h3 class="text-lg font-medium text-gray-800 mb-4">Plugin Arguments</h3>
        <div class="space-y-3">
          <div v-for="(arg, index) in pluginArgs" :key="index" class="flex items-center space-x-3">
            <div class="flex-1">
              <label class="block text-sm font-medium text-gray-700 mb-1">
                Argument {{ index + 1 }}
              </label>
              <input
                v-model="arg.value"
                :placeholder="`Enter argument ${index + 1} value...`"
                class="w-full px-3 py-2 border border-gray-300 rounded-md text-sm focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
              />
              <div class="text-xs text-gray-500 mt-1">
                String, number, boolean, JSON object, or JSON array
              </div>
            </div>
            <button
              @click="removePluginArg(index)"
              class="btn btn-icon btn-danger-ghost"
              :disabled="pluginArgs.length === 1"
            >
              <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16"></path>
              </svg>
            </button>
          </div>
        </div>

        <button @click="addPluginArg" class="btn btn-secondary-ghost btn-sm mt-3">
          <svg class="w-4 h-4 mr-1" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6v6m0 0v6m0-6h6m-6 0H6"></path>
          </svg>
          Add Argument
        </button>
      </div>

      <!-- Test Results -->
      <div v-if="testExecuted" class="mb-6">
        <h3 class="text-lg font-medium text-gray-800 mb-4">Test Results</h3>
        <p v-if="testResults.warning" class="mb-3 rounded bg-yellow-50 p-3 text-sm text-yellow-800" role="status">
          {{ testResults.warning }}
        </p>

        <div v-if="testLoading" class="flex items-center justify-center py-8">
          <div class="animate-spin rounded-full h-8 w-8 border-b-2 border-blue-500"></div>
          <span class="ml-3 text-gray-600">Running test...</span>
        </div>

        <div v-else-if="testError" class="bg-red-50 border-l-4 border-red-500 p-4 rounded-md">
          <div class="text-red-700 font-medium mb-2">Error</div>
          <pre class="text-red-600 text-sm whitespace-pre-wrap">{{ testError }}</pre>
        </div>

        <div v-else class="bg-gray-50 border border-gray-200 rounded-md p-4">
          <div class="mb-3">
            <div class="text-sm font-medium text-gray-700 mb-2">Status:</div>
            <span :class="testResults.success ? 'text-green-600 bg-green-100' : 'text-red-600 bg-red-100'"
                  class="px-2 py-1 rounded text-sm font-medium">
              {{ testResults.success ? 'Success' : 'Failed' }}
            </span>
          </div>

          <div v-if="testResults.result !== null && testResults.result !== undefined">
            <div class="bg-gray-50 rounded-lg p-4">
              <div class="flex items-center space-x-2 mb-3">
                <div class="w-2 h-2 bg-blue-500 rounded-full"></div>
                <span class="text-sm font-medium text-gray-900">Result</span>
              </div>
              <JsonViewer :value="testResults.result" height="auto" />
            </div>
          </div>

          <div v-else class="text-gray-500 italic text-sm">
            No result value returned
          </div>
        </div>
      </div>

      <div v-else class="mb-6">
        <div class="text-center py-8 text-gray-400">
          Configure arguments and run test to see results
        </div>
      </div>
    </div>
    <template #actions>
      <button @click="closeModal" class="btn btn-secondary btn-md">
        Close
      </button>
      <button
        @click="runTest"
        class="btn btn-test-plugin btn-md"
        :disabled="testLoading"
      >
        <span v-if="testLoading" class="w-4 h-4 border-2 border-current border-t-transparent rounded-full animate-spin mr-2"></span>
        {{ testLoading ? 'Running...' : 'Run Test' }}
      </button>
    </template>
  </WorkspaceDialog>
</template>

<script setup>
import WorkspaceDialog from './WorkspaceDialog.vue';
import { ref, watch } from 'vue';
import { hubApi } from '../api';
import JsonViewer from './JsonViewer.vue';

// Props
const props = defineProps({
  show: Boolean,
  pluginId: String,
  pluginContent: String  // Optional: if provided, test this content instead of saved plugin
});

// Emits
const emit = defineEmits(['close']);

// Reactive state
const showModal = ref(false);
const pluginArgs = ref([{ value: '' }]);
const testResults = ref({});
const testLoading = ref(false);
const testError = ref(null);
const testExecuted = ref(false);

// Watch for prop changes
watch(() => props.show, (newVal) => {
  showModal.value = newVal;
  if (newVal) {
    // Only clear results when reopening, keep args intact
    resetResults();
  }
}, { immediate: true });

watch(() => props.pluginId, (newVal) => {
  // Reset everything (including args) only when switching to a different plugin
  resetState();
});

function resetState() {
  pluginArgs.value = [{ value: '' }];
  resetResults();
}

function resetResults() {
  testResults.value = {};
  testError.value = null;
  testExecuted.value = false;
  testLoading.value = false;
}

// Methods
function closeModal() {
  emit('close');
}

// Add plugin argument
function addPluginArg() {
  pluginArgs.value.push({ value: '' });
}

// Remove plugin argument
function removePluginArg(index) {
  if (pluginArgs.value.length > 1) {
    pluginArgs.value.splice(index, 1);
  }
}

function parsePluginArgValue(rawValue) {
  const value = rawValue.trim();
  if (value === '') return null;
  if (value === 'true') return true;
  if (value === 'false') return false;
  if ((value.startsWith('{') && value.endsWith('}')) || (value.startsWith('[') && value.endsWith(']'))) {
    return JSON.parse(value);
  }
  if (!isNaN(value)) return Number(value);
  return value;
}

async function runTest() {
  testLoading.value = true;
  testError.value = null;
  testResults.value = {};
  testExecuted.value = true;
  
  try {
    // Process parameter values, try to convert to appropriate types
    const args = pluginArgs.value.map(arg => parsePluginArgValue(arg.value));

    // Convert args array to map format expected by backend
    const argsMap = {};
    args.forEach((value, index) => {
      argsMap[index.toString()] = value;
    });
    
    let result;
    if (props.pluginContent) {
      // Test with editor content
      result = await hubApi.testPluginContent(props.pluginContent, argsMap);
    } else {
      // Test with saved plugin
      result = await hubApi.testPlugin(props.pluginId, args);
    }
    
    testResults.value = result;
    
    // Handle error message
    if (result.error) {
      testError.value = result.error;
    }
  } catch (error) {
    testError.value = error.message || 'Failed to test plugin';
    testResults.value = { 
      success: false, 
      result: null,
      error: error.message || 'Unknown error occurred'
    };
  } finally {
    testLoading.value = false;
  }
}
</script>

<style scoped>
/* Any component-specific styles can go here */
</style>
