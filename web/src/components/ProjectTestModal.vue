<template>
  <div v-if="showModal" class="fixed inset-0 bg-black bg-opacity-30 flex items-center justify-center z-50">
    <div class="bg-white rounded shadow-lg p-6 w-[1200px] max-h-[90vh] overflow-hidden flex flex-col">
      <div class="flex justify-between items-center mb-4">
        <h3 class="font-bold text-lg">Test Project: {{ projectId }}</h3>
        <button @click="closeModal" class="text-gray-400 hover:text-gray-600">
          <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path>
          </svg>
        </button>
      </div>
      
      <div class="flex flex-1 overflow-hidden" style="min-height: 600px;">
        <!-- Left panel: Input data -->
        <div class="w-1/2 pr-3 flex flex-col overflow-hidden">
          <div class="mb-3">
            <h4 class="text-sm font-medium text-gray-700 mb-2">Select Input Node:</h4>
            <div class="relative">
              <select 
                v-model="selectedInputNode" 
                class="w-full border border-gray-300 rounded-md shadow-sm py-2 pl-3 pr-10 text-sm focus:outline-none focus:ring-1 focus:ring-primary focus:border-primary"
              >
                <option v-for="node in inputNodes" :key="node.id" :value="node.id">
                  {{ node.name }}
                </option>
              </select>
              <div v-if="inputNodesLoading" class="text-sm text-gray-500 mt-2 flex items-center">
                <div class="w-4 h-4 border-2 border-gray-300 border-t-transparent rounded-full animate-spin mr-2"></div>
                Loading input nodes...
              </div>
              <div v-else-if="inputNodesError" role="alert" class="text-sm text-red-700 mt-2">
                {{ inputNodesError }}
              </div>
              <div v-else-if="inputNodes.length === 0" class="text-sm text-gray-500 mt-2">
                No input nodes available
              </div>
            </div>
          </div>
          
          <h4 class="text-sm font-medium text-gray-700 mb-2">Input Data:</h4>
          <div class="flex-1 overflow-hidden border border-gray-200 rounded-md" style="height: 520px;">
            <MonacoEditor 
              v-model:value="inputData" 
              :language="'json'" 
              :read-only="false" 
              class="h-full" 
              :error-lines="jsonError ? [{ line: jsonErrorLine }] : []"
              style="height: 100%; min-height: 500px;"
              @update:value="onInputDataChange"
            />
          </div>
        </div>
        
        <!-- Right panel: Output Results -->
        <div class="w-1/2 pl-3 flex flex-col overflow-hidden">
          <h4 class="text-sm font-medium text-gray-700 mb-2">Output Results:</h4>
          <div class="flex-1 overflow-auto border border-gray-200 rounded-md bg-gray-50 p-3">
            <div v-if="testLoading" class="flex justify-center items-center h-full">
              <div class="animate-spin rounded-full h-8 w-8 border-b-2 border-primary"></div>
            </div>
            
            <div v-else-if="testError" class="bg-red-50 border-l-4 border-red-500 p-4 mb-4">
              <div class="flex">
                <div class="flex-shrink-0">
                  <svg class="h-5 w-5 text-red-500" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                  </svg>
                </div>
                <div class="ml-3">
                  <p class="text-sm text-red-700">{{ testError }}</p>
                </div>
              </div>
            </div>
            
            <div v-else-if="!testExecuted" class="text-center py-8 text-gray-500">
              <p>No results yet. Click "Run Test" to send data to the project.</p>
            </div>
            
            <div v-else class="space-y-6">
              <div v-if="testResults.warning || testResults.timeout" role="status" class="bg-yellow-50 border-l-4 border-yellow-400 p-3 text-sm text-yellow-800">
                {{ testResults.warning || 'The test timed out. Results may be incomplete.' }}
              </div>
              <ul v-if="testResults.runtime_errors?.length" role="alert" class="bg-red-50 border-l-4 border-red-500 p-3 text-sm text-red-700 space-y-1">
                <li v-for="message in testResults.runtime_errors" :key="message">{{ message }}</li>
              </ul>
              <p v-if="Object.keys(outputResults).length === 0" class="text-sm text-gray-500">
                No output nodes are configured for this project.
              </p>
              <div v-for="(results, outputName) in outputResults" :key="outputName">
                <div class="flex justify-between items-center mb-3">
                  <h5 class="font-medium text-gray-700 text-base">Output: {{ outputName }}</h5>
                  <span class="px-2 py-1 bg-green-100 text-green-800 text-sm rounded">
                    {{ results.length }} message(s)
                  </span>
                </div>
                
                <div v-if="results.length === 0" class="text-sm text-gray-500 italic bg-gray-50 p-3 rounded">
                  No messages reached this output.
                </div>
                
                <div v-else class="space-y-4">
                  <div v-for="(result, index) in results" :key="index" class="bg-gray-50 rounded-lg p-4">
                    <div class="flex items-center space-x-2 mb-3">
                      <div class="w-2 h-2 bg-blue-500 rounded-full"></div>
                      <span class="text-sm font-medium text-gray-900">
                        {{ results.length > 1 ? `Message ${index + 1}` : 'Result' }}
                      </span>
                    </div>
                    <JsonViewer :value="cleanResult(result)" height="auto" />
                  </div>
                </div>
              </div>
              
              <div v-if="testResults.isTemp" class="bg-yellow-50 border-l-4 border-yellow-400 p-4 mt-4">
                <div class="flex">
                  <div class="flex-shrink-0">
                    <svg class="h-5 w-5 text-yellow-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                    </svg>
                  </div>
                  <div class="ml-3">
                    <p class="text-sm text-yellow-700">This test used draft configuration.</p>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      
      <div class="flex justify-end mt-6 space-x-3">
        <button 
          @click="runTest" 
          class="btn btn-test-project btn-md"
          :disabled="testLoading || inputNodesLoading || !selectedInputNode"
        >
          <span v-if="testLoading" class="w-4 h-4 border-2 border-current border-t-transparent rounded-full animate-spin mr-2"></span>
          Run Test
        </button>
        <button @click="closeModal" class="btn btn-secondary btn-md">
          Close
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch, onUnmounted } from 'vue';
import { hubApi } from '../api';
import MonacoEditor from './MonacoEditor.vue';
import JsonViewer from './JsonViewer.vue';
import { useDataCacheStore } from '../stores/dataCache';

// Props
const props = defineProps({
  show: Boolean,
  projectId: String,
  projectContent: String  // Optional: if provided, test this content instead of saved project
});

// Emits
const emit = defineEmits(['close']);

// Data cache store
const dataCache = useDataCacheStore();

// Reactive state
const showModal = ref(false);
const defaultInputData = JSON.stringify({
  timestamp: 1698765432,
  event_type: 'login',
  user_id: 'user123',
  source_ip: '192.168.1.100',
  success: true
}, null, 2);
const inputData = ref(defaultInputData);
const testResults = ref({});
const testLoading = ref(false);
const testError = ref(null);
const testExecuted = ref(false);
const selectedInputNode = ref('');
const inputNodes = ref([]);
const inputNodesLoading = ref(false);
const inputNodesError = ref(null);
const outputResults = ref({});
const jsonError = ref(null);
const jsonErrorLine = ref(null);

let viewVersion = 0;
let sampleVersion = 0;

watch(() => [props.show, props.projectId, props.projectContent], ([show, projectId, content]) => {
  const version = ++viewVersion;
  showModal.value = show;
  if (!show) {
    document.removeEventListener('keydown', handleEscKey);
    return;
  }

  document.addEventListener('keydown', handleEscKey);
  testLoading.value = false;
  testResults.value = {};
  testError.value = null;
  testExecuted.value = false;
  outputResults.value = {};
  jsonError.value = null;
  jsonErrorLine.value = null;
  inputNodes.value = [];
  selectedInputNode.value = '';
  const cached = projectId ? dataCache.getTestCache('projects', projectId) : null;
  inputData.value = cached?.inputData || defaultInputData;
  fetchProjectInputs(projectId, content ?? null, cached?.selectedInputNode, version);
}, { immediate: true });

function onInputDataChange(value) {
  sampleVersion++;
  if (props.projectId) {
    const cached = dataCache.getTestCache('projects', props.projectId) || {};
    dataCache.setTestCache('projects', props.projectId, { ...cached, inputData: value });
  }
}

watch(selectedInputNode, async (node) => {
  if (!node) return;
  const projectId = props.projectId;
  const cached = projectId ? dataCache.getTestCache('projects', projectId) || {} : {};
  if (projectId) {
    dataCache.setTestCache('projects', projectId, { ...cached, selectedInputNode: node });
  }
  if (cached.inputData || inputData.value !== defaultInputData) return;

  const version = viewVersion;
  const sample = ++sampleVersion;
  try {
    const response = await hubApi.getSamplerData('input', node);
    if (version !== viewVersion || sample !== sampleVersion || node !== selectedInputNode.value) return;
    const first = Object.values(response?.input || {}).flat().find(entry => entry?.data);
    if (first) inputData.value = JSON.stringify(first.data, null, 2);
  } catch {
    // The test editor keeps its default sample when captured data is unavailable.
  }
});

onUnmounted(() => {
  viewVersion++;
  document.removeEventListener('keydown', handleEscKey);
});

function handleEscKey(event) {
  if (event.key === 'Escape') closeModal();
}

function closeModal() {
  emit('close');
}

async function runTest() {
  if (!selectedInputNode.value) {
    testError.value = 'Please select an input node';
    return;
  }
  
  const version = viewVersion;
  testLoading.value = true;
  testError.value = null;
  testResults.value = {};
  outputResults.value = {};
  testExecuted.value = true;
  // Don't reset jsonError and jsonErrorLine here - let them be reset when needed
  
  try {
    // Parse input data
    let data;
    try {
      data = JSON.parse(inputData.value);
      // Clear JSON errors on successful parse
      jsonError.value = null;
      jsonErrorLine.value = null;
    } catch (e) {
      testError.value = `Invalid JSON: ${e.message}`;
      
      // Extract line number from JSON parse error
      const errorLine = extractErrorLine(e.message, inputData.value);
      if (errorLine) {
        jsonErrorLine.value = errorLine;
        jsonError.value = e.message;
      }
      
      testLoading.value = false;
      return;
    }
    
    const response = props.projectContent != null
      ? await hubApi.testProjectContent(props.projectContent, selectedInputNode.value, data)
      : await hubApi.testProject(props.projectId, selectedInputNode.value, data);
    if (version !== viewVersion) return;
    if (response.success) {
      testResults.value = response;
      outputResults.value = response.outputs || {};
    } else {
      testError.value = response.error || 'Unknown error occurred';
    }
  } catch (e) {
    if (version === viewVersion) testError.value = e.message || 'Failed to test project';
  } finally {
    if (version === viewVersion) testLoading.value = false;
  }
}

// Extract line number from error message (JSON or YAML)
function extractErrorLine(errorMessage, sourceContent = '') {
  if (!errorMessage) return null;
  
  // Handle YAML errors from backend: "yaml-line X:", "yaml: line X:"
  const yamlLineMatch = errorMessage.match(/yaml[:-]?line\s+(\d+)/i);
  if (yamlLineMatch) {
    return parseInt(yamlLineMatch[1]);
  }
  
  // Handle general line format: "line X", "at line X"
  const lineMatch = errorMessage.match(/(?:at\s+)?line\s+(\d+)/i);
  if (lineMatch) {
    return parseInt(lineMatch[1]);
  }
  
  // Handle position-based errors: "position X"
  const posMatch = errorMessage.match(/position\s+(\d+)/i);
  if (posMatch && sourceContent) {
    const position = parseInt(posMatch[1]);
    const lines = sourceContent.substring(0, position).split('\n');
    return lines.length;
  }
  
  return null;
}

// Clean result data for better display
function cleanResult(result) {
  if (!result || typeof result !== 'object') {
    return result;
  }
  
  const cleaned = { ...result };
  
  // Remove or simplify internal technical fields
  delete cleaned._hub_output_timestamp;
  
  // Simplify project node sequence to just show the flow path
  if (cleaned._hub_project_node_sequence) {
    const pns = cleaned._hub_project_node_sequence;
    // Extract meaningful parts: INPUT.name -> RULESET.name -> OUTPUT.name
    const parts = pns.split('.');
    const meaningfulParts = [];
    
    for (let i = 0; i < parts.length; i++) {
      if (parts[i] === 'INPUT' && i + 1 < parts.length) {
        meaningfulParts.push(`Input: ${parts[i + 1]}`);
        i++; // Skip the next part as we already used it
      } else if (parts[i] === 'RULESET' && i + 1 < parts.length) {
        meaningfulParts.push(`Ruleset: ${parts[i + 1]}`);
        i++; // Skip the next part as we already used it
      } else if (parts[i] === 'OUTPUT' && i + 1 < parts.length) {
        meaningfulParts.push(`Output: ${parts[i + 1]}`);
        i++; // Skip the next part as we already used it
      }
    }
    
    if (meaningfulParts.length > 0) {
      cleaned._flow_path = meaningfulParts.join(' → ');
    }
    delete cleaned._hub_project_node_sequence;
  }
  
  // Clean up rule hit information
  if (cleaned._hub_hit_rule_id) {
    cleaned._matched_rule = cleaned._hub_hit_rule_id;
    delete cleaned._hub_hit_rule_id;
  }
  
  // Clean up input information
  if (cleaned._hub_input) {
    cleaned._input_source = cleaned._hub_input;
    delete cleaned._hub_input;
  }
  
  return cleaned;
}

async function fetchProjectInputs(projectId, content, cachedNode, version) {
  inputNodesLoading.value = true;
  inputNodesError.value = null;
  try {
    const response = await hubApi.getProjectInputs(projectId, content);
    if (version !== viewVersion) return;
    if (!response.success) {
      inputNodesError.value = response.error || 'Failed to load project inputs';
      return;
    }
    inputNodes.value = response.inputs || [];
    selectedInputNode.value = inputNodes.value.some(node => node.id === cachedNode)
      ? cachedNode
      : inputNodes.value[0]?.id || '';
  } catch (e) {
    if (version === viewVersion) inputNodesError.value = e.message || 'Failed to load project inputs';
  } finally {
    if (version === viewVersion) inputNodesLoading.value = false;
  }
}
</script>

<style scoped>
/* Any component-specific styles can go here */
</style> 