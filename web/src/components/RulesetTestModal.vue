<template>
  <div v-if="showModal" class="fixed inset-0 bg-black bg-opacity-30 flex items-center justify-center z-50">
    <div class="bg-white rounded shadow-lg p-6 w-[1200px] max-h-[90vh] overflow-hidden flex flex-col">
      <div class="flex justify-between items-center mb-4">
        <h3 class="font-bold text-lg">Test {{ componentLabel }}: {{ componentId }}</h3>
        <button @click="closeModal" class="text-gray-400 hover:text-gray-600">
          <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
          </svg>
        </button>
      </div>
      
      <div class="flex flex-1 overflow-hidden" style="min-height: 500px;">
        <!-- Left panel: Input data -->
        <div class="w-1/2 pr-3 flex flex-col overflow-hidden">
          <h4 class="text-sm font-medium text-gray-700 mb-2">Input Data:</h4>
          <div class="flex-1 overflow-hidden border border-gray-200 rounded-md" style="height: 400px;">
            <MonacoEditor 
              v-model:value="inputData" 
              :language="'json'" 
              :read-only="false" 
              class="h-full" 
              :error-lines="jsonError ? [{ line: jsonErrorLine }] : []"
              style="height: 100%; min-height: 380px;"
              @update:value="onInputDataChange"
            />
          </div>
        </div>
        
        <!-- Right panel: Results -->
        <div class="w-1/2 pl-3 flex flex-col overflow-hidden">
          <h4 class="text-sm font-medium text-gray-700 mb-2">Results:</h4>
          <div class="flex-1 overflow-auto border border-gray-200 rounded-md bg-gray-50" style="max-height: 400px;">
            <div v-if="testLoading" class="flex justify-center items-center h-full">
              <div class="animate-spin rounded-full h-8 w-8 border-b-2 border-primary"></div>
            </div>
            
            <div v-else class="space-y-4">
              <div v-if="testError" class="bg-red-50 border-l-4 border-red-500 p-4 m-3">
                <div class="flex">
                  <div class="flex-shrink-0">
                    <svg class="h-5 w-5 text-red-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                    </svg>
                  </div>
                  <div class="ml-3 flex-1">
                    <p class="text-sm text-red-700 whitespace-pre-wrap break-all">{{ testError }}</p>
                  </div>
                </div>
              </div>

              <div v-if="testWarning" role="status" class="bg-yellow-50 border-l-4 border-yellow-400 p-3 m-3 text-sm text-yellow-800">
                {{ testWarning }}
              </div>

              <div v-if="runtimeErrors.length > 0" class="bg-red-50 border-l-4 border-red-500 p-4 m-3">
                <div class="flex">
                  <div class="flex-shrink-0">
                    <svg class="h-5 w-5 text-red-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                    </svg>
                  </div>
                  <div class="ml-3 flex-1">
                    <p class="text-sm font-medium text-red-700">Runtime Errors</p>
                    <ul class="mt-2 space-y-1 text-sm text-red-700">
                      <li v-for="(runtimeError, index) in runtimeErrors" :key="index" class="whitespace-pre-wrap break-all">
                        {{ runtimeError }}
                      </li>
                    </ul>
                  </div>
                </div>
              </div>

              <div v-if="!testError && testResults.length === 0" class="text-center py-8 px-3 text-gray-500">
                <p v-if="!testExecuted">No results yet. Click "Run Test" to execute.</p>
                <p v-else-if="!testWarning">No output was generated.</p>
              </div>

              <!-- Agent: full tool-call process (only when present) -->
              <div v-if="testResults.length > 0 && isAgent && toolCallsTrace.length > 0" class="mb-4">
                <h5 class="text-sm font-medium text-gray-700 mb-2">Agent trace</h5>
                <div class="border border-gray-200 rounded-lg overflow-hidden bg-white p-2">
                  <AgentTraceViewer :trace="toolCallsTrace" :default-open="false" />
                </div>
              </div>
              <div v-for="(result, index) in testResults" :key="index" class="bg-gray-50 rounded-lg p-4">
                <div class="flex items-center justify-between mb-3">
                  <div class="flex items-center space-x-2">
                    <div class="w-2 h-2 bg-blue-500 rounded-full"></div>
                    <span class="text-sm font-medium text-gray-900">Result {{ index + 1 }}</span>
                  </div>
                  <span v-if="result._HUB_HIT_RULE_ID" class="px-2 py-1 bg-blue-50 text-blue-700 text-xs rounded-md border border-blue-200">
                    {{ result._HUB_HIT_RULE_ID }}
                  </span>
                </div>
                <JsonViewer :value="result" height="auto" />
              </div>
            </div>
          </div>
        </div>
      </div>
      
      <div class="flex justify-end mt-6 space-x-3">
        <button 
          @click="runTest" 
          class="btn btn-test-ruleset btn-lg"
          :class="{ 'btn-loading': testLoading }"
          :disabled="testLoading"
        >
          <span v-if="testLoading" class="w-5 h-5 border-2 border-white border-t-transparent rounded-full animate-spin"></span>
          <span>Run Test</span>
        </button>
        <button @click="closeModal" class="btn btn-secondary btn-lg">
          Close
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onUnmounted, computed } from 'vue';
import { hubApi } from '../api';
import MonacoEditor from './MonacoEditor.vue';
import JsonViewer from './JsonViewer.vue';
import AgentTraceViewer from './AgentTraceViewer.vue';
import { useDataCacheStore } from '../stores/dataCache';

// Props
const props = defineProps({
  show: Boolean,
  rulesetId: String,
  rulesetContent: String,  // Optional: if provided, test this content instead of saved component
  componentType: {          // 'rulesets' or 'agents'
    type: String,
    default: 'rulesets'
  }
});

const componentId = computed(() => props.rulesetId);
const componentLabel = computed(() => props.componentType === 'agents' ? 'Agent' : 'Ruleset');
const isAgent = computed(() => props.componentType === 'agents');

// Emits
const emit = defineEmits(['close']);

// Data cache store
const dataCache = useDataCacheStore();

// Reactive state
const showModal = ref(false);
const inputData = ref('');
const testResults = ref([]);
const toolCallsTrace = ref([]);
const runtimeErrors = ref([]);
const testLoading = ref(false);
const testError = ref(null);
const testWarning = ref(null);
const testExecuted = ref(false);
const jsonError = ref(null);
const jsonErrorLine = ref(null);

// Default test data
const defaultTestData = '{\n  "data": "test data",\n  "data_type": "59",\n  "exe": "/bin/bash",\n  "pid": "1234",\n  "dip": "192.168.1.1",\n  "sip": "192.168.1.2",\n  "dport": "80",\n  "sport": "12345"\n}';

// Debug info on mount
onMounted(() => {
});

// Watch for prop changes
watch(() => props.show, async (newVal) => {
  showModal.value = newVal;
  if (newVal) {
    // Load cached test data when opening modal
    await loadTestData();
    // Add ESC key listener
    document.addEventListener('keydown', handleEscKey);
  } else {
    // Remove ESC key listener
    document.removeEventListener('keydown', handleEscKey);
  }
}, { immediate: true });

watch(() => props.rulesetId, async (newVal, oldVal) => {
  if (newVal !== oldVal && newVal) {
    // Load cached test data for the new ruleset
    await loadTestData();
    // Reset test results when ruleset changes
    testResults.value = [];
    toolCallsTrace.value = [];
    testError.value = null;
    testWarning.value = null;
    runtimeErrors.value = [];
    testExecuted.value = false;
  }
});

// Remove event listener on component unmount
onUnmounted(() => {
  document.removeEventListener('keydown', handleEscKey);
});

// Methods
function closeModal() {
  emit('close');
}

// Handle ESC key press
function handleEscKey(event) {
  if (event.key === 'Escape') {
    closeModal();
  }
}

async function runTest() {
  testLoading.value = true;
  testError.value = null;
  testWarning.value = null;
  testResults.value = [];
  toolCallsTrace.value = [];
  runtimeErrors.value = [];
  testExecuted.value = true;
  jsonError.value = null;
  jsonErrorLine.value = null;
  

  
  try {
    // Parse input data
    let data;
    try {
      data = JSON.parse(inputData.value);
    } catch (e) {
      testError.value = `Invalid JSON: ${e.message}`;
      
      // Try to extract line number from JSON parse error
      const match = e.message.match(/line (\d+)/i) || e.message.match(/position (\d+)/i);
      if (match) {
        jsonErrorLine.value = parseInt(match[1]);
        jsonError.value = e.message;
      }
      
      testLoading.value = false;
      return;
    }
    
    let response;
    if (isAgent.value) {
      if (props.rulesetContent !== undefined && props.rulesetContent.trim() !== '') {
        response = props.rulesetId
          ? await hubApi.testAgent(props.rulesetId, data, props.rulesetContent)
          : await hubApi.testAgentContent(props.rulesetContent, data);
      } else {
        response = await hubApi.testAgent(props.rulesetId, data);
      }
    } else {
      if (props.rulesetContent !== undefined && props.rulesetContent.trim() !== '') {
        response = await hubApi.testRulesetContent(props.rulesetContent, data);
      } else {
        response = await hubApi.testRuleset(props.rulesetId, data);
      }
    }

    if (response.success) {
      testWarning.value = response.warning || (response.timeout ? 'The test timed out. Results may be incomplete.' : null);
      testResults.value = response.results || [];
      toolCallsTrace.value = response.tool_calls_trace || [];
      runtimeErrors.value = response.runtime_errors || [];
    } else {
      testError.value = response.error || 'Unknown error occurred';
      toolCallsTrace.value = [];
      runtimeErrors.value = response.runtime_errors || [];
    }
  } catch (e) {
    testError.value = e.message || `Failed to test ${componentLabel.value.toLowerCase()}`;
  } finally {
    testLoading.value = false;
  }
}

function formatTestResult() {
  if (testError.value) {
    return testError.value;
  } else if (testResults.value.length === 0) {
    return 'No results yet. Click "Run Test" to execute the ruleset.';
  } else {
    return testResults.value.map(result => JSON.stringify(result, null, 2)).join('\n');
  }
}

// Save test data when it changes
function onInputDataChange(newValue) {
  if (props.rulesetId && newValue && newValue.trim() !== '') {
    dataCache.setTestCache(props.componentType, props.rulesetId, newValue);
  }
}



// Load test data for the current ruleset
async function loadTestData() {
  if (props.rulesetId) {
    const cachedData = dataCache.getTestCache(props.componentType, props.rulesetId);
    if (cachedData) {
      inputData.value = cachedData;
      return;
    }
    
    if (!isAgent.value) {
      try {
        const projectNodeSequence = props.rulesetId.startsWith('ruleset.') ? props.rulesetId : `ruleset.${props.rulesetId}`;
        const sampleDataResponse = await hubApi.getSamplerData('ruleset', projectNodeSequence);
        if (sampleDataResponse && sampleDataResponse.ruleset && Object.keys(sampleDataResponse.ruleset).length > 0) {
          let firstSampleData = null;
          for (const [flowPath, samples] of Object.entries(sampleDataResponse.ruleset)) {
            if (Array.isArray(samples) && samples.length > 0) {
              const firstSample = samples[0];
              if (firstSample && firstSample.data) {
                firstSampleData = firstSample.data;
                break;
              }
            }
          }
          
          if (firstSampleData) {
            const sampleJson = JSON.stringify(firstSampleData, null, 2);
            inputData.value = sampleJson;
            dataCache.setTestCache('rulesets', props.rulesetId, sampleJson);
          } else {
            inputData.value = defaultTestData;
          }
        } else {
          inputData.value = defaultTestData;
        }
      } catch (error) {
        console.warn(`Failed to load sample data for ruleset ${props.rulesetId}:`, error);
        inputData.value = defaultTestData;
      }
    } else {
      inputData.value = defaultTestData;
    }
  } else {
    inputData.value = defaultTestData;
  }
}

async function resetState() {
  // Reset test results and errors
  testResults.value = [];
  toolCallsTrace.value = [];
  runtimeErrors.value = [];
  testError.value = null;
  testExecuted.value = false;
  jsonError.value = null;
  jsonErrorLine.value = null;
}
</script>

<style scoped>
/* Any component-specific styles can go here */
</style>
