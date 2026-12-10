<template>
  <!-- Exclude Monaco (including native EditContext) from Vue Flow's global shortcuts. -->
  <div class="monaco-editor-wrapper nokey">
    <div ref="container" class="monaco-editor-container"></div>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onBeforeUnmount, onUnmounted, computed, nextTick } from 'vue';
import monaco from '@/monaco-loader.js';
import { hubApi } from '@/api';
import { useDataCacheStore } from '@/stores/dataCache';
import eventManager from '@/utils/eventManager';


const props = defineProps({
  value: String,
  language: { type: String, default: 'yaml' },
  readOnly: { type: Boolean, default: true },
  errorLines: { type: Array, default: () => [] },
  originalValue: { type: String, default: '' }, // For diff mode
  diffMode: { type: Boolean, default: false }, // Enable diff mode
  componentId: { type: String, default: '' }, // For dynamic field completion (rulesets)
  componentType: { type: String, default: '' }, // Component type (input, output, ruleset)
});

// Properly declare emits
const emit = defineEmits(['update:value', 'save', 'line-change', 'test']);

const container = ref(null);
let editor = null;
let diffEditor = null;
let pasteCleanup = null;

// ---------------------------------------------------------------------------
// Global Cmd+F / Ctrl+F interception
// ---------------------------------------------------------------------------
// Monaco virtualizes content rendering, so the browser's native find can't
// match text outside the visible viewport. We intercept Cmd+F at the window
// level and forward it to the most relevant Monaco editor's built-in find
// widget, which searches the full text model (not the DOM).
//
// We use a window-level singleton so multiple MonacoEditor instances share
// one listener and one "last interacted" tracker.
const FIND_REGISTRY = (window.__monacoFindRegistry__ ||= {
  editors: new Set(),
  lastInteracted: null,
  listenerAttached: false,
});

const isRealFormFieldOutsideMonaco = (el) => {
  if (!el) return false;
  // Inputs INSIDE Monaco (e.g. its own find box) should not block us.
  if (el.closest && el.closest('.monaco-editor')) return false;
  const tag = (el.tagName || '').toLowerCase();
  if (tag === 'input' || tag === 'textarea' || tag === 'select') return true;
  if (el.isContentEditable) return true;
  return false;
};

const isInsideMonacoFindWidget = (el) => {
  return Boolean(el && el.closest && el.closest('.find-widget'));
};

const isMonacoEditorInputArea = (el) => {
  return Boolean(el && el.classList && el.classList.contains('inputarea'));
};

const isEditorVisible = (ed) => {
  try {
    const dom = ed && ed.getDomNode && ed.getDomNode();
    if (!dom || !dom.isConnected) return false;
    const rect = dom.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  } catch {
    return false;
  }
};

const pickFindTarget = () => {
  const last = FIND_REGISTRY.lastInteracted;
  if (last && FIND_REGISTRY.editors.has(last) && isEditorVisible(last)) {
    return last;
  }
  // Fallback: pick the topmost visible editor (highest z-index / latest in set).
  let fallback = null;
  for (const ed of FIND_REGISTRY.editors) {
    if (isEditorVisible(ed)) fallback = ed;
  }
  return fallback;
};

const handleGlobalFindShortcut = (e) => {
  const isFindKey =
    (e.metaKey || e.ctrlKey) &&
    !e.shiftKey &&
    !e.altKey &&
    (e.key === 'f' || e.key === 'F');
  if (!isFindKey) return;
  // Let users keep using browser/native search inside real form inputs.
  if (isRealFormFieldOutsideMonaco(document.activeElement)) return;
  const target = pickFindTarget();
  if (!target) return;
  try {
    target.focus();
    const findAction = target.getAction && target.getAction('actions.find');
    if (!findAction) {
      // Find contribution not loaded; let the browser's native search run.
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    findAction.run();
  } catch {
    // Swallow: if the editor was disposed mid-flight, just no-op.
  }
};

const ensureGlobalFindListener = () => {
  if (FIND_REGISTRY.listenerAttached) return;
  window.addEventListener('keydown', handleGlobalFindShortcut, true);
  FIND_REGISTRY.listenerAttached = true;
};

const registerEditorForFind = (ed) => {
  if (!ed) return;
  FIND_REGISTRY.editors.add(ed);
  try {
    ed.onDidFocusEditorText(() => { FIND_REGISTRY.lastInteracted = ed; });
    ed.onDidFocusEditorWidget(() => { FIND_REGISTRY.lastInteracted = ed; });
  } catch {
    // Ignore if these hooks are unavailable.
  }
  ensureGlobalFindListener();
};

const unregisterEditorForFind = (ed) => {
  if (!ed) return;
  FIND_REGISTRY.editors.delete(ed);
  if (FIND_REGISTRY.lastInteracted === ed) {
    FIND_REGISTRY.lastInteracted = null;
  }
};

// Use unified data cache store
const dataCache = useDataCacheStore();

// Get component lists from unified cache
const inputComponents = computed(() => dataCache.getComponentData('inputs') || []);
const outputComponents = computed(() => dataCache.getComponentData('outputs') || []);
const rulesetComponents = computed(() => dataCache.getComponentData('rulesets') || []);
const pluginComponents = computed(() => dataCache.getComponentData('plugins') || []);
const llmAvailable = computed(() => dataCache.llmAvailable);
const agentComponents = computed(() => llmAvailable.value ? (dataCache.getComponentData('agents') || []) : []);
const skillComponents = computed(() => llmAvailable.value ? (dataCache.getComponentData('skills') || []) : []);

// Smart plugin parameters cache - globally shared, supports event-driven cleanup
const globalPluginParametersCache = ref({});
let eventCleanupFunctions = []

// Initialize plugin parameters cache event listeners
const initializeParametersCache = () => {
  if (eventCleanupFunctions.length > 0) return // Already initialized
  
  // Use unified event manager to listen for plugin component changes
  const componentChangedCleanup = eventManager.on('componentChanged', (data) => {
    const { action, type, id } = data;
    if (type === 'plugins') {
      // console.log(`[Monaco] Plugin ${action}: clearing parameters cache for ${id}`);
      // Clear specific plugin's parameters cache
      if (id && globalPluginParametersCache.value[id]) {
        delete globalPluginParametersCache.value[id];
      }
      // If it's a delete operation, also clear plugin suggestions cache
      if (action === 'deleted') {
        globalPluginSuggestionsCache.clear();
        lastPluginDataHash = '';
      }
    }
  });
  
  // Listen for batch changes
  const pendingChangesCleanup = eventManager.on('pendingChangesApplied', (data) => {
    const { types } = data;
    if (Array.isArray(types) && types.includes('plugins')) {
      // console.log('[Monaco] Clearing all plugin parameters cache due to pending changes');
      globalPluginParametersCache.value = {};
      globalPluginSuggestionsCache.clear();
      lastPluginDataHash = '';
    }
  });
  
  const localChangesCleanup = eventManager.on('localChangesLoaded', (data) => {
    const { types } = data;
    if (Array.isArray(types) && types.includes('plugins')) {
      // console.log('[Monaco] Clearing all plugin parameters cache due to local changes');
      globalPluginParametersCache.value = {};
      globalPluginSuggestionsCache.clear();
      lastPluginDataHash = '';
    }
  });
  
  // Store cleanup functions
  eventCleanupFunctions.push(
    componentChangedCleanup,
    pendingChangesCleanup,
    localChangesCleanup
  );
  
      // console.log('[Monaco] Plugin parameters cache event listeners initialized via EventManager');
};

// Cleanup event listeners
const cleanupParametersCache = () => {
  eventCleanupFunctions.forEach(cleanup => cleanup());
  eventCleanupFunctions = [];
      // console.log('[Monaco] Plugin parameters cache event listeners cleaned up');
};

// Smart plugin parameters fetching (with cache)
const getPluginParameters = async (pluginId) => {
  // Initialize cache listeners
  if (eventCleanupFunctions.length === 0) {
    initializeParametersCache();
  }
  
  // Check cache
  if (globalPluginParametersCache.value[pluginId]) {
    return globalPluginParametersCache.value[pluginId];
  }
  
  try {
          // console.log(`[Monaco] Fetching parameters for plugin: ${pluginId}`);
    const parameters = await hubApi.getPluginParameters(pluginId);
    const result = parameters || [];
    
    // Cache result
    globalPluginParametersCache.value[pluginId] = result;
    
    return result;
  } catch (error) {
    console.warn(`Failed to fetch plugin parameters for ${pluginId}:`, error);
    // Cache empty result to avoid repeated requests
    globalPluginParametersCache.value[pluginId] = [];
    return [];
  }
};

// Plugin parameters cache - smart computed property that returns current cache state
const pluginParametersCache = computed(() => globalPluginParametersCache.value);

// Get dynamic field keys for ruleset completion using unified cache
const dynamicFieldKeys = computed(() => {
  if ((props.componentType === 'ruleset' || props.componentType === 'rulesets') && props.componentId) {
    const rulesetFields = dataCache.rulesetFields.get(props.componentId);
    
    // If no cached data, trigger fetch immediately
    if (!rulesetFields || !rulesetFields.data) {
      dataCache.fetchRulesetFields(props.componentId);
      return [];
    }
    
    const fieldKeys = rulesetFields.data.fieldKeys || [];
    return fieldKeys;
  }
  return [];
});

// Watch for component changes to fetch field data using unified cache
watch([() => props.componentId, () => props.componentType], ([newId, newType], [oldId, oldType]) => {
  if ((newType === 'ruleset' || newType === 'rulesets') && newId && (newId !== oldId || newType !== oldType)) {
    dataCache.fetchRulesetFields(newId);
  }
}, { immediate: true });

// Watch for plugin data changes to invalidate cache
watch([pluginComponents, pluginParametersCache], () => {
  // Clear plugin suggestions cache when plugin data changes
  globalPluginSuggestionsCache.clear();
  lastPluginDataHash = '';
}, { deep: true });

// Watch for dynamic field changes to trigger suggestions
watch(
  () => dynamicFieldKeys.value.length,
  (newLen, oldLen) => {
    if (newLen > 0 && newLen !== oldLen) {
      nextTick(() => {
        if (isEditorValid(editor)) {
          try {
            editor.trigger('dynamic-fields', 'editor.action.triggerSuggest', {});
              } catch (error) {
      // console.warn('Failed to trigger dynamic field suggestions:', error);
    }
        }
      });
    }
  }
);

// Get component lists when component is mounted
onMounted(async () => {
  // Preload component data for autocomplete
  try {
    await dataCache.fetchFeatures();
    const preloadPromises = [
      dataCache.fetchComponents('inputs'),
      dataCache.fetchComponents('outputs'),
      dataCache.fetchComponents('rulesets'),
      dataCache.fetchComponents('plugins'),
    ];
    if (dataCache.llmAvailable) {
      preloadPromises.push(
        dataCache.fetchComponents('agents'),
        dataCache.fetchComponents('skills')
      );
    }
    await Promise.all(preloadPromises);
      } catch (error) {
      // console.warn('Failed to preload component data for Monaco:', error);
    }
  
  // Fetch dynamic field keys for rulesets using unified cache
  if ((props.componentType === 'ruleset' || props.componentType === 'rulesets') && props.componentId) {
    dataCache.fetchRulesetFields(props.componentId);
  }
  
  // Setup Monaco theme
  setupMonacoTheme();
  
  // Completely disable Monaco's built-in YAML language support
  try {
    // Unregister all existing YAML completion providers
    const yamlProviders = monaco.languages.getLanguages().find(lang => lang.id === 'yaml');
    if (yamlProviders) {
      // Redefine YAML language, removing all built-in features
      monaco.languages.setLanguageConfiguration('yaml', {
        wordPattern: /[\w\d_$\-\.]+/g,
        brackets: [],
        autoClosingPairs: [],
        surroundingPairs: [],
        comments: {
          lineComment: '#'
        }
      });
    }
      } catch (e) {
      // console.warn('Failed to disable built-in YAML support:', e);
    }
  
  // Register language providers
  registerLanguageProviders();
  
  // Register editor actions and shortcuts
  registerEditorActions();
  
  // Initialize editor
  initializeEditor();
  
  // Add window resize listener to ensure correct editor layout
  window.addEventListener('resize', handleResize);
  
  // Initial layout adjustment
  setTimeout(() => {
    handleResize();
  }, 200);

  // Plugin parameters cache management is now handled by the global eventManager system above
})

onUnmounted(() => {
  // Remove window size change monitoring
  window.removeEventListener('resize', handleResize);
  // Clean up event listeners
  cleanupParametersCache();
  disposeEditors();
})

// Setup Monaco theme
function setupMonacoTheme() {
  monaco.editor.defineTheme('agentsmith-theme', {
    base: 'vs',
    inherit: true,
    rules: [
      // Simple consistent XML highlighting
      { token: 'tag', foreground: 'e36209', fontStyle: 'bold' },              // XML tags - orange bold
      { token: 'tag.xml', foreground: 'e36209', fontStyle: 'bold' },           
      { token: 'attribute.name', foreground: '0969da', fontStyle: 'bold' },    // Attribute names - blue bold
      { token: 'attribute.name.xml', foreground: '0969da', fontStyle: 'bold' },
      { token: 'attribute.value', foreground: '22863a' },                      // Attribute values - green
      { token: 'attribute.value.xml', foreground: '22863a' },
      { token: 'delimiter', foreground: '6f42c1' },                            // Delimiters - purple
      { token: 'delimiter.xml', foreground: '6f42c1' },
      { token: 'comment', foreground: '6a737d', fontStyle: 'italic' },         // Comments - gray italic
      { token: 'comment.xml', foreground: '6a737d', fontStyle: 'italic' },
      
      // Numbers - tech blue
      { token: 'number', foreground: '0550ae' },
      
      // Keywords - accent orange-red
      { token: 'keyword', foreground: 'cf222e', fontStyle: 'bold' },
      
      // Properties - professional blue
      { token: 'property', foreground: '0969da' },
      
      // Comments - darker gray with italic for better readability
      { token: 'comment', foreground: '57606a', fontStyle: 'italic' },
      
      // Variables - amber for distinction
      { token: 'variable', foreground: 'bf8700' },
      
      // Types - modern purple
      { token: 'type', foreground: '8250df', fontStyle: 'bold' },
      
      // Project component reference keywords - distinct modern colors
      { token: 'project.component', foreground: '0969da', fontStyle: 'bold' },
      { token: 'project.input', foreground: '1a7f37', fontStyle: 'bold' },    // Rich green
      { token: 'project.output', foreground: 'd1242f', fontStyle: 'bold' },   // Modern red
      { token: 'project.ruleset', foreground: '8250df', fontStyle: 'bold' },  // Deep purple
      { token: 'project.agent', foreground: 'bf8700', fontStyle: 'bold' },    // Amber
      
      // YAML specific tokens
      { token: 'key', foreground: '0969da', fontStyle: 'bold' },
      { token: 'delimiter.colon', foreground: '656d76' },
      { token: 'delimiter.dash', foreground: '656d76' },
      
      // Go language tokens
      { token: 'keyword.go', foreground: 'cf222e', fontStyle: 'bold' },
      { token: 'type.go', foreground: '8250df', fontStyle: 'bold' },
      { token: 'function.go', foreground: '6639ba' },

      // XML language tokens
      { token: 'xml.tag', foreground: 'e36209', fontStyle: 'bold' },
      { token: 'xml.attribute.name', foreground: '0969da', fontStyle: 'bold' },
      { token: 'xml.attribute.value', foreground: '22863a' },
      { token: 'xml.delimiter', foreground: '6f42c1' },
      { token: 'xml.comment', foreground: '57606a', fontStyle: 'italic' },
      { token: 'xml.cdata', foreground: '8250df' },
    ],
    colors: {
      // Editor background - clean modern white with subtle warmth
      'editor.background': '#f9fbfe',
      'editor.foreground': '#1f2328',
      
      // Line highlighting - minimal and subtle
      'editor.lineHighlightBackground': '#f6f8fa',
      'editor.lineHighlightBorder': '#d1d9e0',
      
      // Line numbers - modern contrast
      'editorLineNumber.foreground': '#656d76',
      'editorLineNumber.activeForeground': '#1f2328',
      'editorActiveLineNumber.foreground': '#1f2328',
      
      // Selection - sophisticated blue with transparency
      'editor.selectionBackground': '#0969da20',
      'editor.selectionHighlightBackground': '#0969da15',
      'editor.inactiveSelectionBackground': '#0969da10',
      
      // Cursor - professional dark
      'editorCursor.foreground': '#1f2328',
      
      // Error and warning colors - softer but still visible
      'editorError.foreground': '#d1242f',
      'editorError.background': '#fff5f5',
      'editorWarning.foreground': '#bf8700',
      'editorWarning.background': '#fffdf0',
      'editorInfo.foreground': '#0969da',
      
      // Gutter - clean and minimal
      'editorGutter.background': '#f9fbfe',
      'editorGutter.addedBackground': '#1a7f37',
      'editorGutter.deletedBackground': '#d1242f',
      'editorGutter.modifiedBackground': '#0969da',
      
      // Scrollbar - enhanced visibility
      'scrollbarSlider.background': '#8c959f33',
      'scrollbarSlider.hoverBackground': '#8c959f55',
      'scrollbarSlider.activeBackground': '#8c959f77',
      
      // Minimap
      'minimap.background': '#f6f8fa',
      'minimap.selectionHighlight': '#0969da30',
      'minimap.errorHighlight': '#d1242f40',
      'minimap.warningHighlight': '#bf870040',
      
      // Find/replace widget
      'editorWidget.background': '#ffffff',
      'editorWidget.border': '#d1d9e0',
      'editorWidget.foreground': '#1f2328',
      
      // Suggest widget (autocomplete) - enhanced contrast for better readability
      'editorSuggestWidget.background': '#ffffff',
      'editorSuggestWidget.border': '#8c959f',
      'editorSuggestWidget.foreground': '#00ccb8',
      'editorSuggestWidget.selectedBackground': '#0b7999',
      'editorSuggestWidget.selectedForeground': '#ffffff',
      'editorSuggestWidget.highlightForeground': '#0550ae',
      'editorSuggestWidget.focusHighlightForeground': '#ffffff',
      
      // Hover widget - enhanced visibility
      'editorHoverWidget.background': '#ffffff',
      'editorHoverWidget.border': '#8c959f',
      'editorHoverWidget.foreground': '#1f2328',
      
      // Overview ruler
      'editorOverviewRuler.border': '#d1d9e0',
      'editorOverviewRuler.errorForeground': '#d1242f60',
      'editorOverviewRuler.warningForeground': '#bf870060',
      'editorOverviewRuler.infoForeground': '#0969da60',
      
      // Bracket match
      'editorBracketMatch.background': '#0969da20',
      'editorBracketMatch.border': '#0969da',
      
      // Indent guides - enhanced visibility
      'editorIndentGuide.background': '#8c959f40',
      'editorIndentGuide.activeBackground': '#57606a',
      
      // Rulers
      'editorRuler.foreground': '#d1d9e0',
      
      // Code lens - enhanced visibility
      'editorCodeLens.foreground': '#57606a',
      
      // Link
      'editorLink.activeForeground': '#0969da',
    }
  });
  
  monaco.editor.setTheme('agentsmith-theme');
}

// Utility function to deduplicate completion suggestions
function deduplicateCompletions(result, range, prefix) {
  if (result && result.suggestions && Array.isArray(result.suggestions)) {
    const uniqueSuggestions = [];
    const seenLabels = new Set();
    
    result.suggestions.forEach((suggestion, index) => {
      if (suggestion && suggestion.label) {
        const label = suggestion.label.toString().trim();
        
        if (!seenLabels.has(label)) {
          seenLabels.add(label);
          uniqueSuggestions.push({
            label: label,
            kind: suggestion.kind || monaco.languages.CompletionItemKind.Text,
            insertText: suggestion.insertText || label,
            range: suggestion.range || range,
            documentation: suggestion.documentation || '',
            sortText: `${prefix}_${String(index).padStart(3, '0')}_${label}`,
            detail: `${prefix.toUpperCase()}: ${label}`
          });
        }
      }
    });
    
    return {
      suggestions: uniqueSuggestions,
      incomplete: false
    };
  }
  
  return result || { suggestions: [], incomplete: false };
}

function normalizeComponentType(type) {
  return (type || '').toString().trim().toLowerCase();
}

function setModelComponentType(model, type) {
  if (model && typeof model === 'object') {
    model.__agentsmithComponentType = normalizeComponentType(type);
  }
}

function getModelComponentType(model) {
  const modelType = model && typeof model === 'object' ? model.__agentsmithComponentType : '';
  const normalized = normalizeComponentType(modelType);
  return normalized || 'unknown';
}

function isPluginGoModel(model) {
  const componentType = getModelComponentType(model);
  return componentType === 'plugin' || componentType === 'plugins';
}

const goPluginImportSuggestions = [
  {
    label: 'hubredis "AgentSmith-HUB/pluginapi/redis"',
    insertText: 'hubredis "AgentSmith-HUB/pluginapi/redis"',
    documentation: 'Hub Redis API for Yaegi plugins'
  },
  { label: '"bytes"', insertText: '"bytes"', documentation: 'Go standard library bytes package' },
  { label: '"crypto/sha256"', insertText: '"crypto/sha256"', documentation: 'Go standard library SHA-256 package' },
  { label: '"encoding/base64"', insertText: '"encoding/base64"', documentation: 'Go standard library Base64 package' },
  { label: '"encoding/hex"', insertText: '"encoding/hex"', documentation: 'Go standard library hex package' },
  { label: '"encoding/json"', insertText: '"encoding/json"', documentation: 'Go standard library JSON package' },
  { label: '"errors"', insertText: '"errors"', documentation: 'Go standard library errors package' },
  { label: '"fmt"', insertText: '"fmt"', documentation: 'Go standard library fmt package' },
  { label: '"math"', insertText: '"math"', documentation: 'Go standard library math package' },
  { label: '"net/url"', insertText: '"net/url"', documentation: 'Go standard library URL package' },
  { label: '"regexp"', insertText: '"regexp"', documentation: 'Go standard library regexp package' },
  { label: '"sort"', insertText: '"sort"', documentation: 'Go standard library sort package' },
  { label: '"strings"', insertText: '"strings"', documentation: 'Go standard library strings package' },
  { label: '"strconv"', insertText: '"strconv"', documentation: 'Go standard library strconv package' },
  { label: '"time"', insertText: '"time"', documentation: 'Go standard library time package' }
];

const goPluginRedisMembers = [
  { name: 'Get', insertText: 'Get(${1:key})', documentation: 'Get(key string) (string, error)' },
  { name: 'Set', insertText: 'Set(${1:key}, ${2:value}, ${3:0})', documentation: 'Set(key string, value interface{}, expiration int) (string, error)' },
  { name: 'SetNX', insertText: 'SetNX(${1:key}, ${2:value}, ${3:300})', documentation: 'SetNX(key string, value interface{}, expiration int) (bool, error)' },
  { name: 'Incr', insertText: 'Incr(${1:key})', documentation: 'Incr(key string) (int64, error)' },
  { name: 'IncrBy', insertText: 'IncrBy(${1:key}, ${2:1})', documentation: 'IncrBy(key string, value int64) (int64, error)' },
  { name: 'Del', insertText: 'Del(${1:key})', documentation: 'Del(key string) error' },
  { name: 'Expire', insertText: 'Expire(${1:key}, ${2:300})', documentation: 'Expire(key string, expiration int) error' },
  { name: 'HSet', insertText: 'HSet(${1:key}, ${2:field}, ${3:value})', documentation: 'HSet(key, field string, value interface{}) error' },
  { name: 'HGet', insertText: 'HGet(${1:key}, ${2:field})', documentation: 'HGet(key, field string) (string, error)' },
  { name: 'HGetAll', insertText: 'HGetAll(${1:key})', documentation: 'HGetAll(key string) (map[string]string, error)' },
  { name: 'HDel', insertText: 'HDel(${1:key}, ${2:field})', documentation: 'HDel(key, field string) error' },
  { name: 'LPush', insertText: 'LPush(${1:key}, ${2:value}, ${3:100})', documentation: 'LPush(key string, value interface{}, maxLen int64) error' },
  { name: 'LRange', insertText: 'LRange(${1:key}, ${2:0}, ${3:-1})', documentation: 'LRange(key string, start, stop int64) ([]string, error)' },
  { name: 'SAdd', insertText: 'SAdd(${1:key}, ${2:member})', documentation: 'SAdd(key string, member interface{}) (int64, error)' },
  { name: 'SRem', insertText: 'SRem(${1:key}, ${2:member})', documentation: 'SRem(key string, member interface{}) (int64, error)' },
  { name: 'SMembers', insertText: 'SMembers(${1:key})', documentation: 'SMembers(key string) ([]string, error)' },
  { name: 'ZAdd', insertText: 'ZAdd(${1:key}, ${2:1.0}, ${3:member})', documentation: 'ZAdd(key string, score float64, member interface{}) (int64, error)' },
  { name: 'ZRevRange', insertText: 'ZRevRange(${1:key}, ${2:0}, ${3:-1})', documentation: 'ZRevRange(key string, start, stop int64) ([]string, error)' },
  { name: 'ZRemRangeByRank', insertText: 'ZRemRangeByRank(${1:key}, ${2:0}, ${3:-1})', documentation: 'ZRemRangeByRank(key string, start, stop int64) (int64, error)' },
  { name: 'ZRemRangeByScore', insertText: 'ZRemRangeByScore(${1:key}, ${2:"-inf"}, ${3:"+inf"})', documentation: 'ZRemRangeByScore(key string, min, max string) (int64, error)' }
];

const goStdPackageMembers = {
  base64: [
    { name: 'StdEncoding.EncodeToString', insertText: 'StdEncoding.EncodeToString([]byte(${1:value}))', documentation: 'base64.StdEncoding.EncodeToString(src []byte) string' },
    { name: 'StdEncoding.DecodeString', insertText: 'StdEncoding.DecodeString(${1:value})', documentation: 'base64.StdEncoding.DecodeString(s string) ([]byte, error)' }
  ],
  bytes: [
    { name: 'Contains', insertText: 'Contains(${1:b}, ${2:subslice})', documentation: 'bytes.Contains(b, subslice []byte) bool' },
    { name: 'Equal', insertText: 'Equal(${1:a}, ${2:b})', documentation: 'bytes.Equal(a, b []byte) bool' },
    { name: 'NewBufferString', insertText: 'NewBufferString(${1:value})', documentation: 'bytes.NewBufferString(s string) *bytes.Buffer' }
  ],
  errors: [
    { name: 'New', insertText: 'New(${1:message})', documentation: 'errors.New(text string) error' },
    { name: 'Is', insertText: 'Is(${1:err}, ${2:target})', documentation: 'errors.Is(err, target error) bool' }
  ],
  fmt: [
    { name: 'Sprintf', insertText: 'Sprintf(${1:format}, ${2:args})', documentation: 'fmt.Sprintf(format string, a ...any) string' },
    { name: 'Errorf', insertText: 'Errorf(${1:format}, ${2:args})', documentation: 'fmt.Errorf(format string, a ...any) error' },
    { name: 'Sprint', insertText: 'Sprint(${1:args})', documentation: 'fmt.Sprint(a ...any) string' },
    { name: 'Println', insertText: 'Println(${1:args})', documentation: 'fmt.Println(a ...any) (n int, err error)' }
  ],
  hex: [
    { name: 'EncodeToString', insertText: 'EncodeToString(${1:src})', documentation: 'hex.EncodeToString(src []byte) string' },
    { name: 'DecodeString', insertText: 'DecodeString(${1:value})', documentation: 'hex.DecodeString(s string) ([]byte, error)' }
  ],
  json: [
    { name: 'Marshal', insertText: 'Marshal(${1:value})', documentation: 'json.Marshal(v any) ([]byte, error)' },
    { name: 'Unmarshal', insertText: 'Unmarshal(${1:data}, &${2:value})', documentation: 'json.Unmarshal(data []byte, v any) error' },
    { name: 'NewDecoder', insertText: 'NewDecoder(${1:reader})', documentation: 'json.NewDecoder(r io.Reader) *json.Decoder' }
  ],
  math: [
    { name: 'Max', insertText: 'Max(${1:x}, ${2:y})', documentation: 'math.Max(x, y float64) float64' },
    { name: 'Min', insertText: 'Min(${1:x}, ${2:y})', documentation: 'math.Min(x, y float64) float64' },
    { name: 'Round', insertText: 'Round(${1:x})', documentation: 'math.Round(x float64) float64' }
  ],
  regexp: [
    { name: 'MustCompile', insertText: 'MustCompile(${1:pattern})', documentation: 'regexp.MustCompile(str string) *regexp.Regexp' },
    { name: 'MatchString', insertText: 'MatchString(${1:pattern}, ${2:value})', documentation: 'regexp.MatchString(pattern, s string) (matched bool, err error)' }
  ],
  sha256: [
    { name: 'Sum256', insertText: 'Sum256([]byte(${1:value}))', documentation: 'sha256.Sum256(data []byte) [32]byte' }
  ],
  sort: [
    { name: 'Strings', insertText: 'Strings(${1:values})', documentation: 'sort.Strings(x []string)' },
    { name: 'Ints', insertText: 'Ints(${1:values})', documentation: 'sort.Ints(x []int)' },
    { name: 'Slice', insertText: 'Slice(${1:slice}, func(i, j int) bool {\n\t${2:return false}\n})', documentation: 'sort.Slice(x any, less func(i, j int) bool)' }
  ],
  strconv: [
    { name: 'Atoi', insertText: 'Atoi(${1:value})', documentation: 'strconv.Atoi(s string) (int, error)' },
    { name: 'Itoa', insertText: 'Itoa(${1:value})', documentation: 'strconv.Itoa(i int) string' },
    { name: 'ParseInt', insertText: 'ParseInt(${1:value}, ${2:10}, ${3:64})', documentation: 'strconv.ParseInt(s string, base int, bitSize int) (int64, error)' },
    { name: 'FormatInt', insertText: 'FormatInt(${1:value}, ${2:10})', documentation: 'strconv.FormatInt(i int64, base int) string' },
    { name: 'ParseBool', insertText: 'ParseBool(${1:value})', documentation: 'strconv.ParseBool(str string) (bool, error)' },
    { name: 'ParseFloat', insertText: 'ParseFloat(${1:value}, ${2:64})', documentation: 'strconv.ParseFloat(s string, bitSize int) (float64, error)' }
  ],
  strings: [
    { name: 'Contains', insertText: 'Contains(${1:s}, ${2:substr})', documentation: 'strings.Contains(s, substr string) bool' },
    { name: 'HasPrefix', insertText: 'HasPrefix(${1:s}, ${2:prefix})', documentation: 'strings.HasPrefix(s, prefix string) bool' },
    { name: 'HasSuffix', insertText: 'HasSuffix(${1:s}, ${2:suffix})', documentation: 'strings.HasSuffix(s, suffix string) bool' },
    { name: 'ToLower', insertText: 'ToLower(${1:s})', documentation: 'strings.ToLower(s string) string' },
    { name: 'ToUpper', insertText: 'ToUpper(${1:s})', documentation: 'strings.ToUpper(s string) string' },
    { name: 'TrimSpace', insertText: 'TrimSpace(${1:s})', documentation: 'strings.TrimSpace(s string) string' },
    { name: 'Split', insertText: 'Split(${1:s}, ${2:sep})', documentation: 'strings.Split(s, sep string) []string' },
    { name: 'Join', insertText: 'Join(${1:elems}, ${2:sep})', documentation: 'strings.Join(elems []string, sep string) string' },
    { name: 'ReplaceAll', insertText: 'ReplaceAll(${1:s}, ${2:old}, ${3:new})', documentation: 'strings.ReplaceAll(s, old, new string) string' }
  ],
  time: [
    { name: 'Now', insertText: 'Now()', documentation: 'time.Now() Time' },
    { name: 'Since', insertText: 'Since(${1:t})', documentation: 'time.Since(t Time) Duration' },
    { name: 'Unix', insertText: 'Unix(${1:sec}, ${2:nsec})', documentation: 'time.Unix(sec, nsec int64) Time' },
    { name: 'Parse', insertText: 'Parse(${1:layout}, ${2:value})', documentation: 'time.Parse(layout, value string) (Time, error)' }
  ],
  url: [
    { name: 'Parse', insertText: 'Parse(${1:rawURL})', documentation: 'url.Parse(rawURL string) (*url.URL, error)' },
    { name: 'QueryEscape', insertText: 'QueryEscape(${1:value})', documentation: 'url.QueryEscape(s string) string' },
    { name: 'QueryUnescape', insertText: 'QueryUnescape(${1:value})', documentation: 'url.QueryUnescape(s string) (string, error)' }
  ]
};

const goStatementSnippets = [
  { label: 'if', insertText: 'if ${1:condition} {\n\t${2}\n}', documentation: 'Go if statement' },
  { label: 'if err != nil', insertText: 'if err != nil {\n\t${1:return false, err}\n}', documentation: 'Common Go error check' },
  { label: 'for range', insertText: 'for ${1:_, item} := range ${2:items} {\n\t${3}\n}', documentation: 'Go range loop' },
  { label: 'switch', insertText: 'switch ${1:value} {\ncase ${2:condition}:\n\t${3}\ndefault:\n\t${4}\n}', documentation: 'Go switch statement' },
  { label: 'var', insertText: 'var ${1:name} ${2:type}', documentation: 'Go variable declaration' },
  { label: 'const', insertText: 'const ${1:name} = ${2:value}', documentation: 'Go constant declaration' },
  { label: 'map[string]interface{}', insertText: 'map[string]interface{}', documentation: 'Common Go map type' },
  { label: '[]string', insertText: '[]string{${1}}', documentation: 'String slice literal' }
];

const goKeywordSuggestions = [
  'break', 'case', 'chan', 'const', 'continue', 'default', 'defer', 'else',
  'fallthrough', 'for', 'func', 'go', 'goto', 'if', 'import', 'interface',
  'map', 'package', 'range', 'return', 'select', 'struct', 'switch', 'type', 'var'
];

const goBuiltinSuggestions = [
  { label: 'append', insertText: 'append(${1:slice}, ${2:value})', documentation: 'append(slice, elems...)' },
  { label: 'cap', insertText: 'cap(${1:value})', documentation: 'cap(v)' },
  { label: 'copy', insertText: 'copy(${1:dst}, ${2:src})', documentation: 'copy(dst, src)' },
  { label: 'delete', insertText: 'delete(${1:m}, ${2:key})', documentation: 'delete(m, key)' },
  { label: 'len', insertText: 'len(${1:value})', documentation: 'len(v)' },
  { label: 'make', insertText: 'make(${1:type}, ${2:size})', documentation: 'make(t, size)' },
  { label: 'new', insertText: 'new(${1:type})', documentation: 'new(T)' },
  { label: 'panic', insertText: 'panic(${1:value})', documentation: 'panic(v)' },
  { label: 'recover', insertText: 'recover()', documentation: 'recover()' },
  { label: 'bool', insertText: 'bool', documentation: 'Go bool type' },
  { label: 'byte', insertText: 'byte', documentation: 'alias for uint8' },
  { label: 'error', insertText: 'error', documentation: 'Go error interface' },
  { label: 'float64', insertText: 'float64', documentation: 'Go float64 type' },
  { label: 'int', insertText: 'int', documentation: 'Go int type' },
  { label: 'int64', insertText: 'int64', documentation: 'Go int64 type' },
  { label: 'string', insertText: 'string', documentation: 'Go string type' },
  { label: 'true', insertText: 'true', documentation: 'Go boolean literal' },
  { label: 'false', insertText: 'false', documentation: 'Go boolean literal' },
  { label: 'nil', insertText: 'nil', documentation: 'Go nil literal' }
];

function getGoImportStringRange(lineUntilPosition, position) {
  const quoteIndex = Math.max(lineUntilPosition.lastIndexOf('"'), lineUntilPosition.lastIndexOf('`'));
  if (quoteIndex === -1) {
    return null;
  }
  const beforeQuote = lineUntilPosition.slice(0, quoteIndex);
  const aliasMatch = beforeQuote.match(/(?:^|\s)([A-Za-z_][\w]*)\s*$/);
  const aliasName = aliasMatch ? aliasMatch[1] : '';
  const startIndex = aliasName && aliasName !== 'import'
    ? beforeQuote.lastIndexOf(aliasName)
    : quoteIndex;
  return {
    startLineNumber: position.lineNumber,
    endLineNumber: position.lineNumber,
    startColumn: startIndex + 1,
    endColumn: position.column
  };
}

function isInGoImportString(textUntilPosition, lineUntilPosition) {
  if (/^\s*import\s+(?:[A-Za-z_][\w]*\s+)?["`][^"`]*$/.test(lineUntilPosition)) {
    return true;
  }

  const lastImportBlock = textUntilPosition.lastIndexOf('import (');
  const lastCloseParen = textUntilPosition.lastIndexOf(')');
  return lastImportBlock > lastCloseParen && /["`][^"`]*$/.test(lineUntilPosition);
}

function getCompletionKind(kindName, fallback = 'Text') {
  return monaco.languages.CompletionItemKind[kindName] || monaco.languages.CompletionItemKind[fallback];
}

function getGoMemberCompletions(packageName, members, memberPrefix, position, snippetRule, sortGroup) {
  const memberRange = {
    startLineNumber: position.lineNumber,
    endLineNumber: position.lineNumber,
    startColumn: position.column - memberPrefix.length,
    endColumn: position.column
  };

  return {
    suggestions: members.map((item, index) => ({
      label: `${packageName}.${item.name}`,
      filterText: item.filterText || item.name,
      kind: getCompletionKind(item.kind || 'Function', 'Function'),
      documentation: item.documentation,
      insertText: item.insertText,
      insertTextRules: snippetRule,
      range: memberRange,
      sortText: `${sortGroup}_${String(index).padStart(2, '0')}`
    })),
    incomplete: false
  };
}

function getGoGenericSuggestionContext(lineUntilPosition, range) {
  const beforeWord = lineUntilPosition.slice(0, range.startColumn - 1);
  const wordPrefix = lineUntilPosition.slice(range.startColumn - 1);

  if (wordPrefix && !/^[A-Za-z_][\w]*$/.test(wordPrefix)) {
    return { allowed: false, hasPrefix: false, lineStart: false };
  }

  const lineStart = beforeWord.trim() === '';
  if (lineStart) {
    return { allowed: true, hasPrefix: Boolean(wordPrefix), lineStart };
  }

  if (!wordPrefix) {
    return { allowed: false, hasPrefix: false, lineStart: false };
  }

  return {
    allowed: /(?:^|[\s({[,:=+\-*/%!&|^<>])$/.test(beforeWord),
    hasPrefix: true,
    lineStart: false
  };
}

function getGoGenericSuggestions(range, snippetRule, context) {
  const suggestions = [];

  if (context.lineStart) {
    suggestions.push(...goStatementSnippets.map((item, index) => ({
      label: item.label,
      kind: getCompletionKind('Snippet', 'Text'),
      documentation: item.documentation,
      insertText: item.insertText,
      insertTextRules: snippetRule,
      range,
      sortText: `1_snippet_${String(index).padStart(2, '0')}`
    })));
  }

  if (context.hasPrefix) {
    suggestions.push(
      ...goKeywordSuggestions.map((keyword, index) => ({
        label: keyword,
        kind: getCompletionKind('Keyword', 'Text'),
        insertText: keyword,
        range,
        sortText: `2_keyword_${String(index).padStart(2, '0')}`
      })),
      ...goBuiltinSuggestions.map((item, index) => ({
        label: item.label,
        kind: getCompletionKind('Function', 'Text'),
        documentation: item.documentation,
        insertText: item.insertText,
        insertTextRules: /[$]/.test(item.insertText) ? snippetRule : undefined,
        range,
        sortText: `3_builtin_${String(index).padStart(2, '0')}`
      }))
    );
  }

  return suggestions;
}

function getGoPluginCompletions(model, textUntilPosition, lineUntilPosition, range, position) {
  if (!isPluginGoModel(model)) {
    return { suggestions: [], incomplete: false };
  }

  const suggestions = [];
  const snippetRule = monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet;

  if (isInGoImportString(textUntilPosition, lineUntilPosition)) {
    const importRange = getGoImportStringRange(lineUntilPosition, position) || range;
    return {
      suggestions: goPluginImportSuggestions.map((item, index) => ({
        label: item.label,
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: item.documentation,
        insertText: item.insertText,
        range: importRange,
        sortText: `0_import_${String(index).padStart(2, '0')}`
      })),
      incomplete: false
    };
  }

  const packageMemberMatch = lineUntilPosition.match(/\b([A-Za-z_][\w]*)\.([A-Za-z0-9_]*)$/);
  if (packageMemberMatch) {
    const packageName = packageMemberMatch[1];
    const memberPrefix = packageMemberMatch[2] || '';
    if (packageName === 'hubredis') {
      return getGoMemberCompletions(packageName, goPluginRedisMembers, memberPrefix, position, snippetRule, '0_redis');
    }

    const stdMembers = goStdPackageMembers[packageName];
    if (stdMembers) {
      return getGoMemberCompletions(packageName, stdMembers, memberPrefix, position, snippetRule, '0_std');
    }
  }

  const genericContext = getGoGenericSuggestionContext(lineUntilPosition, range);
  if (!genericContext.allowed) {
    return { suggestions: [], incomplete: false };
  }

  suggestions.push(...getGoGenericSuggestions(range, snippetRule, genericContext));
  if (genericContext.lineStart) {
    suggestions.push(
      {
        label: 'package plugin',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Yaegi plugin package declaration',
        insertText: 'package plugin\n',
        insertTextRules: snippetRule,
        range,
        sortText: '0_package'
      },
      {
        label: 'import hubredis',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Import Hub Redis API for Yaegi plugins',
        insertText: 'import hubredis "AgentSmith-HUB/pluginapi/redis"',
        insertTextRules: snippetRule,
        range,
        sortText: '1_import_hubredis'
      },
      {
        label: 'Eval bool',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Plugin Eval signature for check nodes',
        insertText: 'func Eval(${1:args ...interface{\\}}) (bool, error) {\n\t${2:return false, nil}\n}',
        insertTextRules: snippetRule,
        range,
        sortText: '2_eval_bool'
      },
      {
        label: 'Eval interface',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Plugin Eval signature for append/modify/plugin nodes',
        insertText: 'func Eval(${1:args ...interface{\\}}) (interface{}, bool, error) {\n\t${2:return nil, false, nil}\n}',
        insertTextRules: snippetRule,
        range,
        sortText: '3_eval_interface'
      },
      {
        label: 'hubredis.SetNX',
        kind: monaco.languages.CompletionItemKind.Function,
        documentation: 'Scoped Redis SetNX call',
        insertText: 'hubredis.SetNX(${1:key}, ${2:1}, ${3:300})',
        insertTextRules: snippetRule,
        range,
        sortText: '4_hubredis_setnx'
      }
    );
  }

  return { suggestions, incomplete: false };
}

// Global registration flag to prevent conflicts
window.monacoProvidersRegistered = window.monacoProvidersRegistered || false;

// Register language providers
function registerLanguageProviders() {
  // Prevent duplicate registration to avoid Monaco internal conflicts
  if (window.monacoProvidersRegistered) {
    return;
  }
  
  // Register custom YAML language definition for project component keyword syntax highlighting
  monaco.languages.setMonarchTokensProvider('yaml', {
    defaultToken: '',
    ignoreCase: false,
    
    // Token patterns
    tokenizer: {
      root: [
        // Project component references - INPUT/OUTPUT/RULESET/AGENT (must be followed by dot)
        [/\bINPUT(?=\.)/, 'project.input'],
        [/\bOUTPUT(?=\.)/, 'project.output'],
        [/\bRULESET(?=\.)/, 'project.ruleset'],
        [/\bAGENT(?=\.)/, 'project.agent'],
        
        // Comments
        [/#.*$/, 'comment'],
        
        // Strings
        [/"([^"\\]|\\.)*$/, 'string.invalid'],  // non-terminated string
        [/"/, 'string', '@dstring'],
        [/'([^'\\]|\\.)*$/, 'string.invalid'],  // non-terminated string
        [/'/, 'string', '@sstring'],
        
        // Numbers
        [/\d*\.\d+([eE][\-+]?\d+)?/, 'number.float'],
        [/0[xX][0-9a-fA-F]+/, 'number.hex'],
        [/\d+/, 'number'],
        
        // Delimiters
        [/[{}]/, 'delimiter.bracket'],
        [/\[/, 'delimiter.square'],
        [/\]/, 'delimiter.square'],
        [/:(?=\s|$)/, 'delimiter.colon'],
        [/,/, 'delimiter.comma'],
        [/-(?=\s)/, 'delimiter.dash'],
        [/\|/, 'delimiter.pipe'],
        [/>/, 'delimiter.greater'],
        
        // Keys (before colon)
        [/[a-zA-Z_][\w\-]*(?=\s*:)/, 'key'],
        
        // Identifiers
        [/[a-zA-Z_][\w\-]*/, 'identifier'],
        
        // Whitespace
        [/\s+/, ''],
      ],
      
      dstring: [
        [/[^\\"]+/, 'string'],
        [/\\./, 'string.escape'],
        [/"/, 'string', '@pop'],
      ],
      
      sstring: [
        [/[^\\']+/, 'string'],
        [/\\./, 'string.escape'],
        [/'/, 'string', '@pop'],
      ],
    },
  });

  monaco.languages.setMonarchTokensProvider('xml', {
    defaultToken: '',
    ignoreCase: false,

    tokenizer: {
      root: [
        [/<!--/, 'xml.comment', '@comment'],
        [/<!\[CDATA\[/, 'xml.cdata', '@cdata'],
        [/<\?/, 'xml.delimiter', '@processingInstruction'],
        [/<!/, 'xml.delimiter', '@doctype'],
        [/<\/?/, 'xml.delimiter', '@tag'],
        [/[^<]+/, ''],
      ],

      tag: [
        [/[a-zA-Z_][\w:.-]*/, 'xml.tag', '@tagContent'],
        [/\s+/, ''],
        [/\/?>/, 'xml.delimiter', '@pop'],
      ],

      tagContent: [
        [/[a-zA-Z_][\w:.-]*(?=\s*=)/, 'xml.attribute.name'],
        [/=/, 'xml.delimiter'],
        [/"/, 'xml.attribute.value', '@doubleQuotedAttribute'],
        [/'/, 'xml.attribute.value', '@singleQuotedAttribute'],
        [/\s+/, ''],
        [/\/?>/, 'xml.delimiter', '@pop'],
        [/[a-zA-Z_][\w:.-]*/, 'xml.attribute.name'],
      ],

      doubleQuotedAttribute: [
        [/[^"]+/, 'xml.attribute.value'],
        [/"/, 'xml.attribute.value', '@pop'],
      ],

      singleQuotedAttribute: [
        [/[^']+/, 'xml.attribute.value'],
        [/'/, 'xml.attribute.value', '@pop'],
      ],

      comment: [
        [/[^-]+/, 'xml.comment'],
        [/-->/, 'xml.comment', '@pop'],
        [/-/, 'xml.comment'],
      ],

      cdata: [
        [/[^\]]+/, 'xml.cdata'],
        [/\]\]>/, 'xml.cdata', '@pop'],
        [/\]/, 'xml.cdata'],
      ],

      processingInstruction: [
        [/\?>/, 'xml.delimiter', '@pop'],
        [/[^?]+/, 'xml.attribute.value'],
        [/\?/, 'xml.attribute.value'],
      ],

      doctype: [
        [/>/, 'xml.delimiter', '@pop'],
        [/[^>]+/, 'xml.attribute.value'],
      ],
    },
  });



  // YAML language suggestions - for Input/Output/Project components
  monaco.languages.registerCompletionItemProvider('yaml', {
    provideCompletionItems: function(model, position) {
      try {
        const currentLine = model.getLineContent(position.lineNumber);
        const textUntilPosition = model.getValueInRange({
          startLineNumber: 1,
          startColumn: 1,
          endLineNumber: position.lineNumber,
          endColumn: position.column
        });
        
        const lineUntilPosition = currentLine.substring(0, position.column - 1);
        
        const word = model.getWordUntilPosition(position);
        const range = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: word.startColumn,
          endColumn: word.endColumn
        };
        
        let result;
        
        // Get componentType from the current Vue component props
        // Use a global variable to store the current componentType
        const componentType = getModelComponentType(model);
        
        if (componentType === 'input' || componentType === 'inputs') {
          result = getInputCompletions(textUntilPosition, lineUntilPosition, range, position);
        } else if (componentType === 'output' || componentType === 'outputs') {
          result = getOutputCompletions(textUntilPosition, lineUntilPosition, range, position);
        } else if (componentType === 'project' || componentType === 'projects') {
          // Check if this is a project flow definition (in content area)
          if (textUntilPosition.includes('content:') || lineUntilPosition.includes('->') || 
              lineUntilPosition.includes('INPUT.') || lineUntilPosition.includes('OUTPUT.') || 
              lineUntilPosition.includes('RULESET.') || lineUntilPosition.includes('AGENT.')) {
            result = getProjectFlowCompletions(textUntilPosition, lineUntilPosition, range, position);
          } else {
            result = getProjectCompletions(textUntilPosition, lineUntilPosition, range, position);
          }
        } else if (componentType === 'agent' || componentType === 'agents') {
          result = getAgentCompletions(textUntilPosition, lineUntilPosition, range, position);
        } else {
          // Fallback to empty suggestions for unknown types
          result = { suggestions: [] };
        }
        
        // Simple deduplication
        return deduplicateCompletions(result, range, 'yaml');
        
        return { suggestions: [], incomplete: false };
      } catch (error) {
        console.error('YAML completion error:', error);
        return { suggestions: [], incomplete: false };
      }
    },
    
    // Include starting letters of common prefixes to trigger suggestions quickly
    triggerCharacters: [' ', ':', '\n', '\t', '-', '|', '.',
      'I','i','O','o','R','r',  // component prefixes
      'A','a',                  // agent
      'C','c',                  // content
      'T','t',                  // type, tools
      'S','s',                  // skills
      'G','g'                   // grok_pattern
    ]
  });
  


  // XML language suggestions - for Ruleset components
  monaco.languages.registerCompletionItemProvider('xml', {
    provideCompletionItems: function(model, position) {
      try {
        const currentLine = model.getLineContent(position.lineNumber);
        const textUntilPosition = model.getValueInRange({
          startLineNumber: 1,
          startColumn: 1,
          endLineNumber: position.lineNumber,
          endColumn: position.column
        });
        
        const lineUntilPosition = currentLine.substring(0, position.column - 1);
        
        const word = model.getWordUntilPosition(position);
        const range = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: word.startColumn,
          endColumn: word.endColumn
        };
        
        // Get componentType from global variable
        const componentType = getModelComponentType(model);
        
        let result;
        if (componentType === 'ruleset' || componentType === 'rulesets' || componentType === 'unknown') {
          // For ruleset components or unknown XML (assume ruleset for backward compatibility)
          result = getRulesetXmlCompletions(textUntilPosition, lineUntilPosition, range, position);
        } else {
          // For non-ruleset XML, provide empty suggestions
          result = { suggestions: [] };
        }
        
        // Simple deduplication
        return deduplicateCompletions(result, range, 'xml');
        
        return { suggestions: [], incomplete: false };
      } catch (error) {
        console.error('XML completion error:', error);
        return { suggestions: [], incomplete: false };
      }
    },
    
    triggerCharacters: ['<', ' ', '=', '"', '\n', '\t', ',', '(', ')']
  });
  


  // Go language suggestions - for Plugin components
  monaco.languages.registerCompletionItemProvider('go', {
    provideCompletionItems: function(model, position) {
      try {
        const currentLine = model.getLineContent(position.lineNumber);
        const textUntilPosition = model.getValueInRange({
          startLineNumber: 1,
          startColumn: 1,
          endLineNumber: position.lineNumber,
          endColumn: position.column
        });
        
        const lineUntilPosition = currentLine.substring(0, position.column - 1);
        
        const word = model.getWordUntilPosition(position);
        const range = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: word.startColumn,
          endColumn: word.endColumn
        };
        
        return getGoPluginCompletions(model, textUntilPosition, lineUntilPosition, range, position);
      } catch (error) {
        console.error('Go completion error:', error);
        return { suggestions: [], incomplete: false };
      }
    },
    
    triggerCharacters: ['.', '"', '(', ' ', '\n', '\t']
  });
  
  // Mark providers as registered globally
  window.monacoProvidersRegistered = true;
  

}

  // Initialize editor
function initializeEditor() {
  if (!container.value) return;
  
  // Check container dimensions
  const containerRect = container.value.getBoundingClientRect();
  
  // If container has no dimensions, wait and try again
  if (containerRect.width === 0 || containerRect.height === 0) {
    setTimeout(() => initializeEditor(), 100);
    return;
  }
  
  const options = {
    value: props.value || '',
    language: getLanguage(),
    readOnly: props.readOnly,
    automaticLayout: true,
    minimap: { enabled: true },
    scrollBeyondLastLine: false,
    lineNumbers: 'on',
    renderLineHighlight: 'all',
    scrollbar: {
      verticalScrollbarSize: 10,
      horizontalScrollbarSize: 10
    },
    fontSize: 14,
    fontFamily: '"JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace',
    lineHeight: 21,
    tabSize: 2,
    wordWrap: 'on',
    contextmenu: true,
        // Configure completion based on language type and read-only status
    quickSuggestions: props.readOnly ? false : true,
    snippetSuggestions: props.readOnly ? 'none' : 'inline',
    suggestOnTriggerCharacters: !props.readOnly,
    acceptSuggestionOnEnter: props.readOnly ? 'off' : 'on',
    tabCompletion: props.readOnly ? 'off' : 'on',
    suggestSelection: 'first',
    acceptSuggestionOnCommitCharacter: !props.readOnly,
    quickSuggestionsDelay: 100,
    // Disable built-in word completion, keep custom completions
    wordBasedSuggestions: false,
    suggest: {
      showWords: false
    },
    folding: true,
    autoIndent: 'full',
    formatOnPaste: !props.readOnly,
    formatOnType: !props.readOnly,
    // Ensure consistent appearance regardless of read-only state
    renderWhitespace: 'none',
    renderControlCharacters: false,
    renderIndentGuides: true,
    cursorBlinking: props.readOnly ? 'solid' : 'blink',
    cursorStyle: 'line',
    selectOnLineNumbers: true,
    glyphMargin: true,
    lineDecorationsWidth: 10,
    lineNumbersMinChars: 3,
    overviewRulerBorder: false,
    overviewRulerLanes: 2,
    hideCursorInOverviewRuler: props.readOnly,
    // Remove all possible margins and padding
    padding: { top: 0, bottom: 0, left: 0, right: 0 },
    scrollBeyondLastColumn: 0,
    wordWrapColumn: 80,
    wrappingIndent: 'none',
    scrollbar: {
      verticalScrollbarSize: 10,
      horizontalScrollbarSize: 10,
      useShadows: false,
      verticalHasArrows: false,
      horizontalHasArrows: false,
    },
  };
  
  // If diff mode, create diff editor
  if (props.diffMode && props.originalValue !== undefined) {
    diffEditor = monaco.editor.createDiffEditor(container.value, {
      ...options,
      originalEditable: false,
      ignoreTrimWhitespace: false,
      renderOverviewRuler: true,
      renderIndicators: true,
      enableSplitViewResizing: true,
      originalAriaLabel: 'Original',
      modifiedAriaLabel: 'Modified',
      diffWordWrap: 'on',
      diffAlgorithm: 'advanced',
      accessibilityVerbose: true,
      colorDecorators: true,
      scrollBeyondLastLine: false,
      // Remove margins and padding for diff editor
      padding: { top: 0, bottom: 0, left: 0, right: 0 },
      scrollBeyondLastColumn: 0,
      // Optimize diff display for new files
      renderSideBySide: props.originalValue === '' ? false : true,
      // Enable experimental features for better diff display
      experimental: {
        showMoves: true,
      },
      scrollbar: {
        useShadows: false,
        verticalHasArrows: false,
        horizontalHasArrows: false,
        vertical: 'visible',
        horizontal: 'visible',
        verticalScrollbarSize: 10,
        horizontalScrollbarSize: 10,
      }
    });
    
    // Create two models with correct language settings
    const language = getLanguage();
    const originalModel = monaco.editor.createModel(props.originalValue || '', language);
    const modifiedModel = monaco.editor.createModel(props.value || '', language);
    setModelComponentType(originalModel, props.componentType);
    setModelComponentType(modifiedModel, props.componentType);
    
    // No need for metadata - using content-based detection
    
    diffEditor.setModel({
      original: originalModel,
      modified: modifiedModel
    });
    
    // Get the modified editor instance
    editor = diffEditor.getModifiedEditor();
    registerEditorForFind(editor);
    try {
      registerEditorForFind(diffEditor.getOriginalEditor());
    } catch {
      // ignore
    }
    
    // Ensure editor layout is correct
    setTimeout(() => {
      if (diffEditor) {
        diffEditor.layout();
        
        // Configure diff editor options
        const isNewFile = props.originalValue === '';
        
        diffEditor.updateOptions({
          renderSideBySide: !isNewFile, // Side-by-side for existing files, inline for new files
          renderOverviewRuler: true,
        });
        
        // Scroll to first difference if not a new file
        if (!isNewFile) {
          try {
            // Get the line changes from the diff editor
            const lineChanges = diffEditor.getLineChanges();
            if (lineChanges && lineChanges.length > 0) {
              const firstChange = lineChanges[0];
              const modifiedEditor = diffEditor.getModifiedEditor();
              if (modifiedEditor && firstChange.modifiedStartLineNumber) {
                modifiedEditor.revealLineInCenter(firstChange.modifiedStartLineNumber);
              }
            }
          } catch (error) {
            console.warn('Failed to scroll to first difference:', error);
          }
        }
      }
    }, 300);
  } else {
    // Create regular editor
    editor = monaco.editor.create(container.value, options);
    registerEditorForFind(editor);
    setModelComponentType(editor.getModel(), props.componentType);
    
    // No need for metadata - using content-based detection
    
    // Reset decorations array for new editor
    currentDecorations = [];
    
    // Explicitly set the value after creation
    if (props.value) {
      try {
        editor.setValue(props.value);
      } catch (error) {
        console.warn('Failed to set initial editor value:', error);
      }
    }
  }
  
  installPlainTextPasteHandler(editor);

  // Add save shortcut (Cmd+S on Mac, Ctrl+S on Windows/Linux)
  try {
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, function() {
      const content = editor.getValue();
      emit('save', content);
    });
  } catch (error) {
    console.warn('Failed to add save command:', error);
  }
  
  // Add test shortcut (Cmd+D on Mac, Ctrl+D on Windows/Linux)
  try {
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyD, function() {
      // Emit a custom event for test action
      emit('test');
    });
  } catch (error) {
    console.warn('Failed to add test command:', error);
  }
  
  // Listen for content changes
  try {
    editor.onDidChangeModelContent(() => {
      const content = editor.getValue();
      emit('update:value', content);
    });
  } catch (error) {
    console.warn('Failed to add content change listener:', error);
  }
  
  // Listen for cursor position changes (for line-based validation)
  try {
    editor.onDidChangeCursorPosition((e) => {
      const lineNumber = e.position.lineNumber;
      emit('line-change', lineNumber);
    });
  } catch (error) {
    console.warn('Failed to add cursor position change listener:', error);
  }
  
  // Highlight error lines
  updateErrorLines(props.errorLines);
  
  // Force layout after a short delay
  setTimeout(() => {
    try {
      if (isEditorValid(editor)) {
        editor.layout();
        const currentValue = editor.getValue();
        
        if (currentValue.length === 0 && props.value) {
          editor.setValue(props.value);
        }
        
        // Force another layout after setting value
        setTimeout(() => {
          if (isEditorValid(editor)) {
            editor.layout();
            
            // Force consistent top spacing by updating editor options
            editor.updateOptions({
              padding: { top: 0, bottom: 0, left: 0, right: 0 },
              scrollBeyondLastLine: false,
              scrollBeyondLastColumn: 0
            });
          }
        }, 50);
      }
    } catch (error) {
      console.warn('Failed to layout editor:', error);
    }
  }, 100);
}

// Get editor language
function getLanguage() {
  switch (props.language) {
    case 'xml':
      return 'xml';
    case 'yaml':
      return 'yaml';
    case 'go':
      return 'go';
    default:
      return 'json';
  }
}

function getInsertionEndSelection(selection, text) {
  const normalized = String(text || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const lines = normalized.split('\n');
  const endLineNumber = selection.startLineNumber + lines.length - 1;
  const endColumn = lines.length === 1
    ? selection.startColumn + lines[0].length
    : lines[lines.length - 1].length + 1;

  return new monaco.Selection(endLineNumber, endColumn, endLineNumber, endColumn);
}

function installPlainTextPasteHandler(editorInstance) {
  if (!isEditorValid(editorInstance) || props.readOnly) return;

  if (pasteCleanup) {
    pasteCleanup();
    pasteCleanup = null;
  }

  const domNode = editorInstance.getDomNode && editorInstance.getDomNode();
  if (!domNode) return;

  const handlePaste = (event) => {
    if (!isEditorValid(editorInstance) || props.readOnly) return;

    const target = event.target;
    if (isInsideMonacoFindWidget(target) || !isMonacoEditorInputArea(target)) return;

    const clipboardText = event.clipboardData?.getData('text/plain');
    if (clipboardText === undefined || clipboardText === '') return;

    const selections = editorInstance.getSelections?.() || [editorInstance.getSelection()];
    const validSelections = selections.filter(Boolean);
    if (validSelections.length === 0) return;

    event.preventDefault();
    event.stopPropagation();

    const edits = validSelections.map((selection) => ({
      range: selection,
      text: clipboardText,
      forceMoveMarkers: true,
    }));
    const cursorState = validSelections.map((selection) => (
      getInsertionEndSelection(selection, clipboardText)
    ));

    editorInstance.pushUndoStop();
    editorInstance.executeEdits('plain-text-paste', edits, cursorState);
    editorInstance.pushUndoStop();
  };

  domNode.addEventListener('paste', handlePaste, true);
  pasteCleanup = () => {
    domNode.removeEventListener('paste', handlePaste, true);
  };
}



// Helper function to check if editor is valid and not disposed
function isEditorValid(editorInstance) {
  if (!editorInstance) return false;
  try {
    // Try to access a basic property to check if editor is still valid
    editorInstance.getModel();
    return true;
  } catch (error) {
    return false;
  }
}

// Store current decorator IDs
let currentDecorations = [];

// Update error line highlighting
function updateErrorLines(errorLines) {
  if (!isEditorValid(editor)) return;
  
  try {
    // Create a new decorator
    let newDecorations = [];
    
    // If there are any error lines, create a decorator
    if (errorLines && errorLines.length > 0) {
      newDecorations = errorLines.map(error => {
        const lineNum = typeof error === 'object' ? error.line : parseInt(error);
        if (isNaN(lineNum) || lineNum <= 0) return null;
        
        return {
          range: new monaco.Range(lineNum, 1, lineNum, 1),
          options: {
            isWholeLine: true,
            linesDecorationsClassName: 'monaco-error-line-decoration',
            className: 'monaco-error-line',
            hoverMessage: {
              value: typeof error === 'object' && error.message ? error.message : 'Error in this line'
            }
          }
        };
      }).filter(Boolean);
    }
    
    // Update decorator: Remove old and apply new
    currentDecorations = editor.deltaDecorations(currentDecorations, newDecorations);
  } catch (error) {
    console.warn('Failed to update error lines:', error);
  }
}

// Monitoring value changes
watch(() => props.value, (newValue) => {
  if (editor && editor.getModel() && newValue !== editor.getValue()) {
    try {
      editor.setValue(newValue || '');
    } catch (error) {
      console.warn('Failed to set editor value:', error);
    }
  }
});

// Monitor language changes
watch(() => props.language, (newLanguage) => {
  if (editor && editor.getModel()) {
    try {
      const model = editor.getModel();
      if (model) {
        monaco.editor.setModelLanguage(model, getLanguage());
        
        // Set component type metadata for XML completion when switching to XML
        if (getLanguage() === 'xml') {
          model._associatedResource = { componentType: props.componentType };
        }
      }
    } catch (error) {
      console.warn('Failed to set editor language:', error);
    }
  }
});

// Monitor read-only status changes
watch(() => props.readOnly, (newReadOnly) => {
  if (isEditorValid(editor)) {
    try {
      editor.updateOptions({ readOnly: newReadOnly });
      if (newReadOnly) {
        if (pasteCleanup) {
          pasteCleanup();
          pasteCleanup = null;
        }
      } else {
        installPlainTextPasteHandler(editor);
      }
    } catch (error) {
      console.warn('Failed to update editor options:', error);
    }
  }
});

// Monitor error line changes
watch(() => props.errorLines, (newErrorLines) => {
  updateErrorLines(newErrorLines);
});

// Monitor diff mode changes
watch(() => [props.diffMode, props.originalValue], ([newDiffMode, newOriginalValue]) => {
  if (newDiffMode !== (diffEditor !== null)) {
    // The mode has changed and a new editor needs to be created
    disposeEditors();
    initializeEditor();
  } else if (isEditorValid(diffEditor) && newOriginalValue !== undefined) {
    try {
      // Only update the content of the original model
      const originalModel = diffEditor.getOriginalEditor().getModel();
      if (originalModel) {
        originalModel.setValue(newOriginalValue);
      }
    } catch (error) {
      console.warn('Failed to update diff editor original value:', error);
    }
  }
}, { deep: true });

// Monitor componentId changes to fetch field keys for rulesets using unified cache
watch(() => [props.componentType, props.componentId], ([newType, newId], [oldType, oldId]) => {
  if ((newType === 'ruleset' || newType === 'rulesets') && newId && (newId !== oldId || newType !== oldType)) {
    dataCache.fetchRulesetFields(newId);
  }

  // Keep completion context bound to each Monaco model.
  if (isEditorValid(editor)) {
    setModelComponentType(editor.getModel(), newType);
  }
  if (isEditorValid(diffEditor)) {
    setModelComponentType(diffEditor.getOriginalEditor().getModel(), newType);
    setModelComponentType(diffEditor.getModifiedEditor().getModel(), newType);
  }
});

// Handle window size changes
function handleResize() {
  try {
    if (isEditorValid(editor)) {
      editor.layout();
    }
    if (isEditorValid(diffEditor)) {
      diffEditor.layout();
    }
  } catch (error) {
    console.warn('Failed to resize editor:', error);
  }
}

// Cleaning before component destruction
onBeforeUnmount(() => {
  // Remove window size change monitoring
  window.removeEventListener('resize', handleResize);
  // Clean up event listeners
  cleanupParametersCache();
  disposeEditors();
});

// Clean up editor instance
function disposeEditors() {
  if (pasteCleanup) {
    pasteCleanup();
    pasteCleanup = null;
  }

  try {
    if (isEditorValid(editor)) {
      unregisterEditorForFind(editor);
      editor.dispose();
    }
  } catch (error) {
    console.warn('Failed to dispose editor:', error);
  } finally {
    editor = null;
    currentDecorations = []; // Reset decorator array
  }
  
  try {
    if (isEditorValid(diffEditor)) {
      try {
        unregisterEditorForFind(diffEditor.getOriginalEditor());
        unregisterEditorForFind(diffEditor.getModifiedEditor());
      } catch {
        // ignore
      }
      diffEditor.dispose();
    }
  } catch (error) {
    console.warn('Failed to dispose diff editor:', error);
  } finally {
    diffEditor = null;
  }
}

// Register editor actions and shortcut keys
function registerEditorActions() {
  // Register intelligent code formatting action
  monaco.editor.addEditorAction({
    id: 'smart-format',
    label: 'Smart Format Document',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyMod.Shift | monaco.KeyCode.KeyF
    ],
    contextMenuGroupId: 'navigation',
    contextMenuOrder: 1.5,
    run: function(editor) {
      // Intelligent formatting based on language type
      const model = editor.getModel();
      if (!model) return;
      
      const language = model.getLanguageId();
      const fullText = model.getValue();
      
      if (language === 'yaml') {
        formatYamlDocument(editor, fullText);
      } else if (language === 'xml') {
        formatXmlDocument(editor, fullText);
      } else if (language === 'go') {
        formatGoDocument(editor, fullText);
      }
    }
  });
  
  // Registration intelligent annotation switching
  monaco.editor.addEditorAction({
    id: 'toggle-smart-comment',
    label: 'Toggle Smart Comment',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyCode.Slash
    ],
    contextMenuGroupId: 'navigation',
    contextMenuOrder: 3.5,
    run: function(editor) {
      const model = editor.getModel();
      if (!model) return;
      
      const language = model.getLanguageId();
      toggleSmartComment(editor, language);
    }
  });
  
  // Suggested actions for quick registration completion
  monaco.editor.addEditorAction({
    id: 'trigger-suggest',
    label: 'Trigger Suggest',
    keybindings: [
      monaco.KeyMod.CtrlCmd | monaco.KeyCode.Space
    ],
    run: function(editor) {
      editor.trigger('keyboard', 'editor.action.triggerSuggest', {});
    }
  });
}

function formatYamlDocument(editor, content) {
  try {
    const lines = content.split('\n');
    const formattedLines = lines.map(line => {
      line = line.trimEnd();
      
      // Normalized indentation (2 spaces)
      const match = line.match(/^(\s*)(.*)/);
      if (match) {
        const indent = match[1];
        const content = match[2];
        const indentLevel = Math.floor(indent.length / 2);
        return '  '.repeat(indentLevel) + content;
      }
      
      return line;
    });
    
    const formattedContent = formattedLines.join('\n');
    const model = editor.getModel();
    const fullRange = model.getFullModelRange();
    
    editor.executeEdits('format-yaml', [{
      range: fullRange,
      text: formattedContent
    }]);
  } catch (error) {
    console.warn('YAML formatting error:', error);
  }
}

function formatXmlDocument(editor, content) {
  try {
    let formatted = content
      .replace(/></g, '>\n<')
      .replace(/^\s*\n/gm, '')
      .trim();
    
    const lines = formatted.split('\n');
    let indentLevel = 0;
    const formattedLines = lines.map(line => {
      const trimmed = line.trim();
      
      if (trimmed.startsWith('</')) {
        indentLevel = Math.max(0, indentLevel - 1);
      }
      
      const indentedLine = '    '.repeat(indentLevel) + trimmed;
      
      if (trimmed.startsWith('<') && !trimmed.startsWith('</') && !trimmed.endsWith('/>')) {
        indentLevel++;
      }
      
      return indentedLine;
    });
    
    const formattedContent = formattedLines.join('\n');
    const model = editor.getModel();
    const fullRange = model.getFullModelRange();
    
    editor.executeEdits('format-xml', [{
      range: fullRange,
      text: formattedContent
    }]);
  } catch (error) {
    console.warn('XML formatting error:', error);
  }
}

function formatGoDocument(editor, content) {
  try {
    const lines = content.split('\n');
    let indentLevel = 0;
    let inString = false;
    
    const formattedLines = lines.map(line => {
      const trimmed = line.trim();
      
      if (trimmed.includes('{') && !inString) {
        const indentedLine = '\t'.repeat(indentLevel) + trimmed;
        indentLevel++;
        return indentedLine;
      } else if (trimmed.includes('}') && !inString) {
        indentLevel = Math.max(0, indentLevel - 1);
        return '\t'.repeat(indentLevel) + trimmed;
      } else {
        return '\t'.repeat(indentLevel) + trimmed;
      }
    });
    
    const formattedContent = formattedLines.join('\n');
    const model = editor.getModel();
    const fullRange = model.getFullModelRange();
    
    editor.executeEdits('format-go', [{
      range: fullRange,
      text: formattedContent
    }]);
  } catch (error) {
    console.warn('Go formatting error:', error);
  }
}

// Smart comment toggle
function toggleSmartComment(editor, language) {
  const selection = editor.getSelection();
  if (!selection) return;
  
  const model = editor.getModel();
  if (!model) return;
  
  let commentPrefix = '';
  switch (language) {
    case 'yaml':
      commentPrefix = '# ';
      break;
    case 'xml':
      editor.trigger('keyboard', 'editor.action.blockComment', {});
      return;
    case 'go':
      commentPrefix = '// ';
      break;
    default:
      return;
  }
  
  const startLine = selection.startLineNumber;
  const endLine = selection.endLineNumber;
  
  const edits = [];
  let isCommenting = false;
  
  // Check if comments need to be added or removed
  for (let i = startLine; i <= endLine; i++) {
    const line = model.getLineContent(i);
    const trimmed = line.trim();
    if (trimmed && !trimmed.startsWith(commentPrefix.trim())) {
      isCommenting = true;
      break;
    }
  }
  
  // Execute comment or uncomment
  for (let i = startLine; i <= endLine; i++) {
    const line = model.getLineContent(i);
    const trimmed = line.trim();
    
    if (trimmed) {
      if (isCommenting) {
        // Add comment
        const firstNonWhitespace = line.search(/\S/);
        if (firstNonWhitespace >= 0) {
          edits.push({
            range: {
              startLineNumber: i,
              startColumn: firstNonWhitespace + 1,
              endLineNumber: i,
              endColumn: firstNonWhitespace + 1
            },
            text: commentPrefix
          });
        }
      } else {
        // Remove comment
        const commentIndex = line.indexOf(commentPrefix);
        if (commentIndex >= 0) {
          edits.push({
            range: {
              startLineNumber: i,
              startColumn: commentIndex + 1,
              endLineNumber: i,
              endColumn: commentIndex + 1 + commentPrefix.length
            },
            text: ''
          });
        }
      }
    }
  }
  
  if (edits.length > 0) {
    editor.executeEdits('toggle-comment', edits);
  }
}

// Input component smart completion
function getInputCompletions(fullText, lineText, range, position) {
  const suggestions = [];
  
  // Special handling: check if it's completion after INPUT.
  const currentWord = getCurrentWord(lineText, position.column);
  if (currentWord.includes('.')) {
    const [prefix, partial] = currentWord.split('.');
    const partialLower = (partial || '').toLowerCase();
    
    if (prefix === 'INPUT') {
      
              if (inputComponents.value.length > 0) {
          // Suggest all INPUT components (including those with temporary versions)
          inputComponents.value.forEach(input => {
            if ((!partial || input.id.toLowerCase().includes(partialLower)) && 
                !suggestions.some(s => s.label === input.id)) {
              suggestions.push({
                label: input.id,
                kind: monaco.languages.CompletionItemKind.Reference,
                documentation: `Input component: ${input.id}`,
                insertText: input.id,
                range: range
              });
            }
          });
      } else {
        // If no input components, add a hint
        suggestions.push({
          label: 'No input components available',
          kind: monaco.languages.CompletionItemKind.Text,
          documentation: 'No input components found. Please create input components first.',
          insertText: '',
          range: range
        });
      }
      
      return { suggestions };
    }
  }
  
  // 解析当前YAML上下文
  const context = parseYamlContext(fullText, lineText, position);

  
  // 根据不同的上下文提供精确的补全
  let result;
  if (context.isInValue) {
    result = getInputValueCompletions(context, range, fullText);
  } else if (context.isInKey) {
    result = getInputKeyCompletions(context, range, fullText);
  } else {
    // 默认情况 - 根据当前层级和已有配置提供建议
    result = getDefaultInputCompletions(fullText, context, range);
  }
  
  return result;
}

// 解析YAML上下文
function parseYamlContext(fullText, lineText, position) {
  const lines = fullText.split('\n');
  const currentLineIndex = position.lineNumber - 1;
  const beforeCursor = lineText.substring(0, position.column - 1);
  const afterCursor = lineText.substring(position.column - 1);
  
  const context = {
    currentLine: lineText,
    beforeCursor,
    afterCursor,
    indentLevel: getIndentLevel(lineText),
    isInKey: false,
    isInValue: false,
    currentKey: '',
    currentSection: '',
    parentSections: [],
    lineIndex: currentLineIndex
  };
  
  // 检测是否在值位置（冒号后面）
  const colonIndex = beforeCursor.lastIndexOf(':');
  if (colonIndex !== -1) {
    const afterColon = beforeCursor.substring(colonIndex + 1);
    // 冒号后面都算在值位置，统一处理
    context.isInValue = true;
    // 提取键名
    const beforeColon = beforeCursor.substring(0, colonIndex).trim();
    context.currentKey = beforeColon.split(/\s+/).pop() || '';
    // 提取当前值（用于过滤），去除前后空格
    context.currentValue = afterColon.trim();
  } else {
    // 在键位置
    context.isInKey = true;
  }
  
  // 解析当前所在的配置段
  context.parentSections = getYamlSections(lines, currentLineIndex);
  if (context.parentSections.length > 0) {
    context.currentSection = context.parentSections[context.parentSections.length - 1];
    // 添加父配置段信息，用于嵌套配置段的判断
    if (context.parentSections.length > 1) {
      context.parentSection = context.parentSections[context.parentSections.length - 2];
    }
  }
  
  return context;
}

// 获取YAML配置段层级
function getYamlSections(lines, currentLineIndex) {
  const sections = [];
  const currentIndent = getIndentLevel(lines[currentLineIndex] || '');
  
  // 向上查找父级配置段
  for (let i = currentLineIndex - 1; i >= 0; i--) {
    const line = lines[i];
    if (line.trim() === '') continue;
    
    const lineIndent = getIndentLevel(line);
    if (lineIndent < currentIndent) {
      const match = line.match(/^\s*([^:]+):/);
      if (match) {
        sections.unshift(match[1].trim());
        if (lineIndent === 0) break;
      }
    }
  }
  
  return sections;
}

// Input值补全
function getInputValueCompletions(context, range, fullText) {
  const suggestions = [];
  
  // type属性值补全
  if (context.currentKey === 'type') {

    // 使用固定的输入类型列表，确保总是有枚举提示
    const availableInputTypes = [
      { value: 'kafka', description: 'Apache Kafka input source' },
      { value: 'kafka_azure', description: 'Azure Event Hubs (Kafka) input source' },
      { value: 'kafka_aws', description: 'AWS MSK (Kafka) input source' },
      { value: 'aliyun_sls', description: 'Alibaba Cloud SLS input source' }
    ];
    
    // 获取当前已输入的部分，用于过滤
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    availableInputTypes.forEach((type, index) => {
      // 如果没有输入或者当前类型包含输入的文本
      if (!currentValue || type.value.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === type.value)) {
          // 计算排序权重：完全匹配 > 前缀匹配 > 包含匹配
          let sortWeight = '2'; // 默认包含匹配
          if (currentValue && type.value.toLowerCase() === currentValue) {
            sortWeight = '0'; // 完全匹配
          } else if (currentValue && type.value.toLowerCase().startsWith(currentValue)) {
            sortWeight = '1'; // 前缀匹配
          }
          
          suggestions.push({
            label: type.value,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: type.description,
            insertText: type.value,
            range: range,
            sortText: `${sortWeight}_${String(index).padStart(2, '0')}_${type.value}`,
            detail: `Input Type: ${type.value}` // 添加详细信息以便区分
          });
        }
      }
    });
  }
  
  // compression属性值补全
  else if (context.currentKey === 'compression') {
    const compressionTypes = ['none', 'gzip', 'snappy', 'lz4', 'zstd'];
    // 获取当前已输入的部分，用于过滤
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    compressionTypes.forEach(comp => {
      // 如果没有输入或者当前类型包含输入的文本
      if (!currentValue || comp.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === comp)) {
          suggestions.push({
            label: comp,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: `${comp} compression`,
            insertText: comp,
            range: range,
            sortText: comp.toLowerCase().startsWith(currentValue) ? `0_${comp}` : `1_${comp}` // 前缀匹配优先
          });
        }
      }
    });
  }
  
  // offset_reset属性值补全
  else if (context.currentKey === 'offset_reset') {
    const offsetResetTypes = [
      { value: 'earliest', description: 'Start from the beginning of the topic when no committed offset exists (recommended)' },
      { value: 'latest', description: 'Start from the end of the topic when no committed offset exists (only new messages)' },
      { value: 'none', description: 'Fail if no committed offset exists' }
    ];
    // 获取当前已输入的部分，用于过滤
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    offsetResetTypes.forEach((type, index) => {
      // 如果没有输入或者当前类型包含输入的文本
      if (!currentValue || type.value.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === type.value)) {
          // 计算排序权重：完全匹配 > 前缀匹配 > 包含匹配
          let sortWeight = '2'; // 默认包含匹配
          if (currentValue && type.value.toLowerCase() === currentValue) {
            sortWeight = '0'; // 完全匹配
          } else if (currentValue && type.value.toLowerCase().startsWith(currentValue)) {
            sortWeight = '1'; // 前缀匹配
          }
          
          suggestions.push({
            label: type.value,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: type.description,
            insertText: type.value,
            range: range,
            sortText: `${sortWeight}_${String(index).padStart(2, '0')}_${type.value}`,
            detail: `Offset Reset Strategy: ${type.value}` // 添加详细信息以便区分
          });
        }
      }
    });
  }
  
  // balancer属性值补全（kafka输入）
  else if (context.currentKey === 'balancer' && context.currentSection === 'kafka') {
    const balancerTypes = [
      { value: 'RangeAndCooperativeSticky', description: 'Combination of Range and CooperativeSticky balancers (recommended)' },
      { value: 'RangeAndRoundRobin', description: 'Combination of Range and RoundRobin balancers' },
      { value: 'StickyAndCooperativeSticky', description: 'Combination of Sticky and CooperativeSticky balancers' },
      { value: 'RoundRobinAndCooperativeSticky', description: 'Combination of RoundRobin and CooperativeSticky balancers' },
      { value: 'CooperativeSticky', description: 'Cooperative sticky balancer for minimal partition movement' },
      { value: 'Sticky', description: 'Sticky balancer to minimize partition reassignments' },
      { value: 'Range', description: 'Range balancer assigns contiguous partitions' },
      { value: 'RoundRobin', description: 'Round-robin balancer distributes partitions evenly' }
    ];
    
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    balancerTypes.forEach((type, index) => {
      if (!currentValue || type.value.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === type.value)) {
          // 计算排序权重：完全匹配 > 前缀匹配 > 包含匹配
          let sortWeight = '2'; // 默认包含匹配
          if (currentValue && type.value.toLowerCase() === currentValue) {
            sortWeight = '0'; // 完全匹配
          } else if (currentValue && type.value.toLowerCase().startsWith(currentValue)) {
            sortWeight = '1'; // 前缀匹配
          }
          
          suggestions.push({
            label: type.value,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: type.description,
            insertText: type.value,
            range: range,
            sortText: `${sortWeight}_${String(index).padStart(2, '0')}_${type.value}`,
            detail: `Kafka Consumer Balancer: ${type.value}`
          });
        }
      }
    });
  }
  
  // enable属性值补全
  else if (context.currentKey === 'enable') {
    const enableValues = ['true', 'false'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    enableValues.forEach(val => {
      if (!currentValue || val.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: val,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: val === 'true' ? 'Enable feature' : 'Disable feature',
          insertText: val,
          range: range,
          sortText: val.toLowerCase().startsWith(currentValue) ? `0_${val}` : `1_${val}` // 前缀匹配优先
        });
      }
    });
  }
  
  // mechanism属性值补全
  else if (context.currentKey === 'mechanism') {
    const mechanisms = ['plain', 'scram-sha-256', 'scram-sha-512'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    mechanisms.forEach(mech => {
      if (!currentValue || mech.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === mech)) {
          suggestions.push({
            label: mech,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: `SASL ${mech} mechanism`,
            insertText: mech,
            range: range,
            sortText: mech.toLowerCase().startsWith(currentValue) ? `0_${mech}` : `1_${mech}` // 前缀匹配优先
          });
        }
      }
    });
  }
  
  // skip_verify属性值补全
  else if (context.currentKey === 'skip_verify') {
    const skipVerifyValues = ['true', 'false'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    skipVerifyValues.forEach(val => {
      if (!currentValue || val.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: val,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: val === 'true' ? 'Skip TLS certificate verification' : 'Enable TLS certificate verification',
          insertText: val,
          range: range,
          sortText: val.toLowerCase().startsWith(currentValue) ? `0_${val}` : `1_${val}` // 前缀匹配优先
        });
      }
    });
  }

  // idempotent 布尔值补全（kafka 输出）
  else if (context.currentKey === 'idempotent' && (context.currentSection === 'kafka')) {
    const boolValues = ['true', 'false'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    boolValues.forEach(val => {
      if (!currentValue || val.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: val,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: val === 'true' ? 'Enable idempotent write (default)' : 'Disable idempotent write (may avoid IdempotentWrite ACL)',
          insertText: val,
          range: range,
          sortText: val.toLowerCase().startsWith(currentValue) ? `0_${val}` : `1_${val}`
        });
      }
    });
  }
  
  // Cursor_position attribute value completion
  else if (context.currentKey === 'cursor_position') {
    const cursorPositions = ['BEGIN_CURSOR', 'END_CURSOR'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    cursorPositions.forEach(pos => {
      if (!currentValue || pos.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: pos,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: pos === 'BEGIN_CURSOR' ? 'Start from beginning' : 'Start from end',
          insertText: pos,
          range: range,
          sortText: pos.toLowerCase().startsWith(currentValue) ? `0_${pos}` : `1_${pos}` // 前缀匹配优先
        });
      }
    });
  }
  
  // Suggested endpoint format
  else if (context.currentKey === 'endpoint') {
    suggestions.push({
      label: 'region.log.aliyuncs.com',
      kind: monaco.languages.CompletionItemKind.Snippet,
      documentation: 'Aliyun SLS endpoint format',
      insertText: 'cn-beijing.log.aliyuncs.com',
      range: range
    });
  }
  
  // grok_pattern value completion
  else if (context.currentKey === 'grok_pattern') {
    const grokPatterns = [
      { 
        value: '%{COMBINEDAPACHELOG}', 
        description: 'Apache combined log format (IP, user, timestamp, request, status, bytes, referer, user-agent)' 
      },
      { 
        value: '%{IP:client} %{WORD:method} %{URIPATHPARAM:request} %{NUMBER:bytes} %{NUMBER:duration}', 
        description: 'Simple HTTP log format with IP, method, request, bytes, and duration' 
      },
      { 
        value: '%{TIMESTAMP_ISO8601:timestamp} %{LOGLEVEL:level} %{GREEDYDATA:message}', 
        description: 'Standard log format with ISO8601 timestamp, log level, and message' 
      },
      { 
        value: '%{IP:source_ip} - %{USER:user} [%{HTTPDATE:timestamp}] "%{WORD:method} %{URIPATHPARAM:request} %{WORD:protocol}/%{NUMBER:version}" %{NUMBER:status} %{NUMBER:bytes}', 
        description: 'Extended HTTP log format with user, protocol version, and status' 
      },
      { 
        value: '(?<timestamp>\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}Z) (?<client_ip>\\d+\\.\\d+\\.\\d+\\.\\d+) (?<method>GET|POST|PUT|DELETE) (?<path>/[a-zA-Z0-9/_-]*)', 
        description: 'Custom regex pattern for timestamp, IP, HTTP method, and path' 
      },
      { 
        value: '(?<timestamp>\\d{4}-\\d{2}-\\d{2} \\d{2}:\\d{2}:\\d{2}) (?<level>\\w+) (?<message>.*)', 
        description: 'Custom regex pattern for timestamp, log level, and message' 
      },
      { 
        value: '(?<ip>\\d+\\.\\d+\\.\\d+\\.\\d+):(?<port>\\d+) (?<action>\\w+)', 
        description: 'Custom regex pattern for IP with port and action' 
      }
    ];
    
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    grokPatterns.forEach((pattern, index) => {
      if (!currentValue || pattern.value.toLowerCase().includes(currentValue) || 
          pattern.description.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: pattern.value,
          kind: monaco.languages.CompletionItemKind.Snippet,
          documentation: pattern.description,
          insertText: pattern.value,
          range: range,
          sortText: `${pattern.value.toLowerCase().startsWith(currentValue) ? '0' : '1'}_${String(index).padStart(2, '0')}_${pattern.value}`,
          detail: `Grok Pattern: ${pattern.description.split(' ')[0]}...`
        });
      }
    });
  }
  
  // Array item suggestion - only provides formatting hints
  else if (context.currentKey === 'brokers' || context.beforeCursor.includes('- ')) {
    suggestions.push({
      label: 'broker-address:port',
      kind: monaco.languages.CompletionItemKind.Snippet,
      documentation: 'Kafka broker address format',
      insertText: 'localhost:9092',
      range: range
    });
  }
  
  return { suggestions };
}

// Input键补全
function getInputKeyCompletions(context, range, fullText) {
  let suggestions = [];
  
  // 根级别配置
  if (context.indentLevel === 0) {
    const hasType = fullText.includes('type:');
    if (!hasType) {
      // 'type' should be suggested first when absent
      suggestions.push({
        label: 'type',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Input source type - choose from: kafka, kafka_azure, kafka_aws, aliyun_sls',
        insertText: 'type:',
        range: range,
        sortText: '000_type'
      });
    }
    
    // Provide corresponding configuration sections based on type
    const typeMatch = fullText.match(/type:\s*(kafka|kafka_azure|kafka_aws|aliyun_sls)/);
    if (typeMatch) {
      const inputType = typeMatch[1];
      
      if (inputType === 'kafka' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Kafka input configuration section',
          insertText: [
            'kafka:',
            '  brokers:',
            '    - "localhost:9092"',
            '  topic: "topic-name"',
            '  group: "group-name"',
            '  compression: "none"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (inputType === 'kafka_azure' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Azure Event Hubs (Kafka) input configuration section',
          insertText: [
            'kafka:',
            '  brokers:',
            '    - "namespace.servicebus.windows.net:9093"',
            '  topic: "topic-name"',
            '  group: "group-name"',
            '  compression: "none"',
            '  sasl:',
            '    enable: true',
            '    mechanism: "plain"',
            '    username: "$ConnectionString"',
            '    password: "Endpoint=sb://namespace.servicebus.windows.net/;SharedAccessKeyName=..."'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (inputType === 'kafka_aws' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'AWS MSK (Kafka) input configuration section',
          insertText: [
            'kafka:',
            '  brokers:',
            '    - "b-1.cluster.kafka.region.amazonaws.com:9092"',
            '  topic: "topic-name"',
            '  group: "group-name"',
            '  compression: "none"',
            '  sasl:',
            '    enable: true',
            '    mechanism: "scram-sha-512"',
            '    username: "username"',
            '    password: "password"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (inputType === 'aliyun_sls' && !fullText.includes('aliyun_sls:')) {
        suggestions.push({
          label: 'aliyun_sls',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Aliyun SLS input configuration section',
          insertText: 'aliyun_sls:\n  endpoint: "cn-beijing.log.aliyuncs.com"\n  access_key_id: "YOUR_ACCESS_KEY_ID"\n  access_key_secret: "YOUR_ACCESS_KEY_SECRET"\n  project: "project-name"\n  logstore: "logstore-name"\n  consumer_group_name: "consumer-group"\n  consumer_name: "consumer-name"\n  cursor_position: "BEGIN_CURSOR"\n  query: "*"',
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
    }
  }
  
  // Kafka配置段内部 (supports all kafka types)
  else if (context.currentSection === 'kafka') {
    const kafkaKeys = [
      { key: 'brokers', desc: 'Kafka broker addresses' },
      { key: 'topic', desc: 'Kafka topic name' },
      { key: 'group', desc: 'Consumer group name' },
      { key: 'compression', desc: 'Message compression type' },
      { key: 'offset_reset', desc: 'Where to start consuming when no committed offset exists' },
      { key: 'balancer', desc: 'Consumer balancer strategy for partition assignment' },
      { key: 'sasl', desc: 'SASL authentication configuration' },
      { key: 'tls', desc: 'TLS configuration' }
    ];
    
    kafkaKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // TLS配置段内部
  else if (context.currentSection === 'tls') {
    const tlsKeys = [
      { key: 'cert_path', desc: 'Path to client certificate file' },
      { key: 'key_path', desc: 'Path to client private key file' },
      { key: 'ca_file_path', desc: 'Path to CA certificate file' },
      { key: 'skip_verify', desc: 'Skip TLS verification' }
    ];
    
    tlsKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // SASL配置段内部
  else if (context.currentSection === 'sasl') {
    const saslKeys = [
      { key: 'enable', desc: 'Enable SASL authentication' },
      { key: 'mechanism', desc: 'SASL mechanism' },
      { key: 'username', desc: 'SASL username' },
      { key: 'password', desc: 'SASL password' }
    ];
    
    saslKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // Aliyun SLS配置段内部
  else if (context.currentSection === 'aliyun_sls') {
    const slsKeys = [
      { key: 'endpoint', desc: 'SLS service endpoint' },
      { key: 'access_key_id', desc: 'Access key ID' },
      { key: 'access_key_secret', desc: 'Access key secret' },
      { key: 'project', desc: 'SLS project name' },
      { key: 'logstore', desc: 'SLS logstore name' },
      { key: 'consumer_group_name', desc: 'Consumer group name' },
      { key: 'consumer_name', desc: 'Consumer name' },
      { key: 'cursor_position', desc: 'Cursor start position' },
      { key: 'cursor_start_time', desc: 'Unix timestamp (ms) for start cursor' },
      { key: 'query', desc: 'Log query filter' }
    ];
    
    slsKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // Root-level grok_pattern suggestion
  if (context.indentLevel === 0 && !fullText.includes('grok_pattern:')) {
    suggestions.push({
      label: 'grok_pattern',
      kind: monaco.languages.CompletionItemKind.Property,
      documentation: 'Grok pattern for parsing log data. If configured, input will parse message field using this pattern. If not configured, data will be treated as JSON by default.',
      insertText: 'grok_pattern:',
      range: range,
      sortText: '001_grok_pattern'
    });
  }

  if (context.indentLevel === 0 && !fullText.includes('grok_field:')) {
    suggestions.push({
      label: 'grok_field',
      kind: monaco.languages.CompletionItemKind.Property,
      documentation: 'Grok field for parsing log data. If configured, input will parse message field using this field. If not configured, message field will be parsed by default.',
      insertText: 'grok_field:',
      range: range,
      sortText: '002_grok_field'
    });
  }
  
  // Clean root-level meta suggestions if type already present
  if (context.indentLevel === 0 && fullText.includes('type:')) {
    suggestions = suggestions.filter(item => item.label !== 'name' && item.label !== 'enable');
  }
  
  return { suggestions };
}

// 默认Input补全
function getDefaultInputCompletions(fullText, context, range) {
  const suggestions = [];
  
  // 完整配置模板
  if (!fullText.includes('type:')) {
    suggestions.push(
      {
        label: 'Kafka Input Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Kafka input configuration',
        insertText: [
          'type: kafka',
          'kafka:',
          '  brokers:',
          '    - "localhost:9092"',
          '  topic: "topic-name"',
          '  group: "consumer-group"',
          '  compression: "none"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Azure Event Hubs Input Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Azure Event Hubs (Kafka) input configuration',
        insertText: [
          'type: kafka_azure',
          'kafka:',
          '  brokers:',
          '    - "namespace.servicebus.windows.net:9093"',
          '  topic: "topic-name"',
          '  group: "consumer-group"',
          '  compression: "none"',
          '  sasl:',
          '    enable: true',
          '    mechanism: "plain"',
          '    username: "$ConnectionString"',
          '    password: "Endpoint=sb://namespace.servicebus.windows.net/;SharedAccessKeyName=..."'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'AWS MSK Input Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete AWS MSK (Kafka) input configuration',
        insertText: [
          'type: kafka_aws',
          'kafka:',
          '  brokers:',
          '    - "b-1.cluster.kafka.region.amazonaws.com:9092"',
          '  topic: "topic-name"',
          '  group: "consumer-group"',
          '  compression: "none"',
          '  sasl:',
          '    enable: true',
          '    mechanism: "scram-sha-512"',
          '    username: "username"',
          '    password: "password"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Aliyun SLS Input Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Aliyun SLS input configuration',
        insertText: [
          'type: aliyun_sls',
          'aliyun_sls:',
          '  endpoint: "cn-beijing.log.aliyuncs.com"',
          '  access_key_id: "YOUR_ACCESS_KEY_ID"',
          '  access_key_secret: "YOUR_ACCESS_KEY_SECRET"',
          '  project: "project-name"',
          '  logstore: "logstore-name"',
          '  consumer_group_name: "consumer-group"',
          '  consumer_name: "consumer-name"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      }
    );
  }
  
  return { suggestions };
}

// Output组件智能补全
function getOutputCompletions(fullText, lineText, range, position) {
  const suggestions = [];
  
  // 特殊处理：检查是否是OUTPUT.后的补全
  const currentWord = getCurrentWord(lineText, position.column);
  if (currentWord.includes('.')) {
    const [prefix, partial] = currentWord.split('.');
    const partialLower = (partial || '').toLowerCase();
    
    if (prefix === 'OUTPUT' && outputComponents.value.length > 0) {
      // Suggest all OUTPUT components (including those with temporary versions)
      outputComponents.value.forEach(output => {
        if ((!partial || output.id.toLowerCase().includes(partialLower)) && 
            !suggestions.some(s => s.label === output.id)) {
          suggestions.push({
            label: output.id,
            kind: monaco.languages.CompletionItemKind.Reference,
            documentation: `Output component: ${output.id}`,
            insertText: output.id,
            range: range
          });
        }
      });
      
      return { suggestions };
    }
  }
  
  // 解析当前YAML上下文
  const context = parseYamlContext(fullText, lineText, position);

  
  // 根据不同的上下文提供精确的补全
  let result;
  if (context.isInValue) {
    result = getOutputValueCompletions(context, range, fullText);
  } else if (context.isInKey) {
    result = getOutputKeyCompletions(context, range, fullText);
  } else {
    // 默认情况 - 根据当前层级和已有配置提供建议
    result = getDefaultOutputCompletions(fullText, context, range);
  }
  
  return result;
}

// Output值补全
function getOutputValueCompletions(context, range, fullText) {
  const suggestions = [];
  
  // type属性值补全
  if (context.currentKey === 'type') {

    // 使用固定的输出类型列表，确保总是有枚举提示
    const availableOutputTypes = [
      { value: 'kafka', description: 'Apache Kafka output destination' },
      { value: 'kafka_azure', description: 'Azure Event Hubs (Kafka) output' },
      { value: 'kafka_aws', description: 'AWS MSK (Kafka) output' },
      { value: 'elasticsearch', description: 'Elasticsearch output destination' },
      { value: 'clickhouse', description: 'ClickHouse output destination' },
      { value: 'aliyun_sls', description: 'Alibaba Cloud SLS output destination' },
      { value: 'print', description: 'Console print output for debugging' }
    ];
    
    // 获取当前已输入的部分，用于过滤
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    availableOutputTypes.forEach((type, index) => {
      // 如果没有输入或者当前类型包含输入的文本
      if (!currentValue || type.value.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === type.value)) {
          // 计算排序权重：完全匹配 > 前缀匹配 > 包含匹配
          let sortWeight = '2'; // 默认包含匹配
          if (currentValue && type.value.toLowerCase() === currentValue) {
            sortWeight = '0'; // 完全匹配
          } else if (currentValue && type.value.toLowerCase().startsWith(currentValue)) {
            sortWeight = '1'; // 前缀匹配
          }
          
          suggestions.push({
            label: type.value,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: type.description,
            insertText: type.value,
            range: range,
            sortText: `${sortWeight}_${String(index).padStart(2, '0')}_${type.value}`,
            detail: `Output Type: ${type.value}` // 添加详细信息以便区分
          });
        }
      }
    });
  }
  
  // compression属性值补全
  else if (context.currentKey === 'compression') {
    const compressionTypes = ['none', 'gzip', 'snappy', 'lz4', 'zstd'];
    // 获取当前已输入的部分，用于过滤
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    compressionTypes.forEach(comp => {
      // 如果没有输入或者当前类型包含输入的文本
      if (!currentValue || comp.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === comp)) {
          suggestions.push({
            label: comp,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: `${comp} compression`,
            insertText: comp,
            range: range,
            sortText: comp.toLowerCase().startsWith(currentValue) ? `0_${comp}` : `1_${comp}` // 前缀匹配优先
          });
        }
      }
    });
  }
  
  // endpoint格式建议
  else if (context.currentKey === 'endpoint') {
    suggestions.push({
      label: 'region.log.aliyuncs.com',
      kind: monaco.languages.CompletionItemKind.Snippet,
      documentation: 'Aliyun SLS endpoint format',
      insertText: 'cn-beijing.log.aliyuncs.com',
      range: range
    });
  }
  
  // 数组项格式建议
  else if (context.currentKey === 'brokers' || context.currentKey === 'hosts' || context.beforeCursor.includes('- ')) {
    if (context.currentSection === 'kafka' || context.beforeCursor.includes('brokers')) {
      suggestions.push({
        label: 'broker-host:port',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Kafka broker address format',
        insertText: '${1:broker-host}:${2:9092}',
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      });
    } else if (context.currentSection === 'elasticsearch') {
      suggestions.push({
        label: 'http://host:port',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Elasticsearch host URL format',
        insertText: 'http://localhost:9200',
        range: range
      });
    } else if (context.currentSection === 'clickhouse') {
      suggestions.push({
        label: 'http://host:port',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'ClickHouse HTTP endpoint format (default port: 8123, HTTPS: 8443)',
        insertText: 'http://localhost:8123',
        range: range
      });
    }
  }
  
  // 时间间隔建议
  else if (context.currentKey === 'flush_dur') {
    const durations = ['1s', '5s', '10s', '30s', '1m', '5m'];
    durations.forEach(dur => {
      if (!suggestions.some(s => s.label === dur)) {
        suggestions.push({
          label: dur,
          kind: monaco.languages.CompletionItemKind.Value,
          documentation: `Flush duration: ${dur}`,
          insertText: dur,
          range: range
        });
      }
    });
  }
  
  // 数值建议
  else if (context.currentKey === 'batch_size') {
    const sizes = ['100', '500', '1000', '5000', '10000'];
    sizes.forEach(size => {
      if (!suggestions.some(s => s.label === size)) {
        suggestions.push({
          label: size,
          kind: monaco.languages.CompletionItemKind.Value,
          documentation: `Batch size: ${size} documents`,
          insertText: size,
          range: range
        });
      }
    });
  }

  // Elasticsearch version value completion (v7/v8/v9)
  else if (context.currentKey === 'version' && context.currentSection === 'elasticsearch') {
    const versions = ['v7', 'v8', 'v9'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';

    versions.forEach(ver => {
      if (!currentValue || ver.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: ver,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: `Elasticsearch server version: ${ver}`,
          insertText: ver,
          range: range,
          sortText: ver.toLowerCase().startsWith(currentValue) ? `0_${ver}` : `1_${ver}`
        });
      }
    });
  }

  // ES auth type属性值补全
  else if (context.currentKey === 'type' && context.currentSection === 'auth') {
    const authTypes = ['basic', 'api_key', 'bearer'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    authTypes.forEach(type => {
      if (!currentValue || type.toLowerCase().includes(currentValue)) {
        if (!suggestions.some(s => s.label === type)) {
          let description = '';
          switch (type) {
            case 'basic':
              description = 'Basic authentication with username/password';
              break;
            case 'api_key':
              description = 'API key authentication';
              break;
            case 'bearer':
              description = 'Bearer token authentication';
              break;
          }
          
          suggestions.push({
            label: type,
            kind: monaco.languages.CompletionItemKind.EnumMember,
            documentation: description,
            insertText: type,
            range: range,
            sortText: type.toLowerCase().startsWith(currentValue) ? `0_${type}` : `1_${type}` // 前缀匹配优先
          });
        }
      }
    });
  }
  
  // skip_verify属性值补全
  else if (context.currentKey === 'skip_verify') {
    const skipVerifyValues = ['true', 'false'];
    const currentValue = context.currentValue ? context.currentValue.toLowerCase() : '';
    
    skipVerifyValues.forEach(val => {
      if (!currentValue || val.toLowerCase().includes(currentValue)) {
        suggestions.push({
          label: val,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: val === 'true' ? 'Skip TLS certificate verification' : 'Enable TLS certificate verification',
          insertText: val,
          range: range,
          sortText: val.toLowerCase().startsWith(currentValue) ? `0_${val}` : `1_${val}` // 前缀匹配优先
        });
      }
    });
  }
  
  return { suggestions };
}

// Output键补全
function getOutputKeyCompletions(context, range, fullText) {
  let suggestions = [];
  
  // 根级别配置
  if (context.indentLevel === 0) {
    const hasType = fullText.includes('type:');
    if (!hasType) {
      suggestions.push({
        label: 'type',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Output destination type - choose from: kafka, kafka_azure, kafka_aws, elasticsearch, clickhouse, aliyun_sls, print',
        insertText: 'type:',
        range: range,
        sortText: '000_type'
      });
    }
    
    // 根据type提供相应的配置段
    const typeMatch = fullText.match(/type:\s*(kafka|kafka_azure|kafka_aws|elasticsearch|clickhouse|aliyun_sls|print)/);
    if (typeMatch) {
      const outputType = typeMatch[1];
      
      if (outputType === 'kafka' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Kafka output configuration section',
          insertText: 'kafka:\n  brokers:\n    - "localhost:9092"\n  topic: "topic-name"\n  compression: "none"',
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (outputType === 'kafka_azure' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Azure Event Hubs (Kafka) output configuration section',
          insertText: [
            'kafka:',
            '  brokers:',
            '    - "namespace.servicebus.windows.net:9093"',
            '  topic: "topic-name"',
            '  key: "key-field"',
            '  compression: "none"',
            '  sasl:',
            '    enable: true',
            '    mechanism: "plain"',
            '    username: "$ConnectionString"',
            '    password: "Endpoint=sb://namespace.servicebus.windows.net/;SharedAccessKeyName=..."'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (outputType === 'kafka_aws' && !fullText.includes('kafka:')) {
        suggestions.push({
          label: 'kafka',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'AWS MSK (Kafka) output configuration section',
          insertText: [
            'kafka:',
            '  brokers:',
            '    - "b-1.cluster.kafka.region.amazonaws.com:9092"',
            '  topic: "topic-name"',
            '  key: "key-field"',
            '  compression: "none"',
            '  sasl:',
            '    enable: true',
            '    mechanism: "scram-sha-512"',
            '    username: "username"',
            '    password: "password"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (outputType === 'elasticsearch' && !fullText.includes('elasticsearch:')) {
        suggestions.push({
          label: 'elasticsearch',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Elasticsearch output configuration section with auth and version example',
          insertText: [
            'elasticsearch:',
            '  hosts:',
            '    - "https://localhost:9200"',
            '  index: "index-name"',
            '  # elasticsearch version: v7, v8, v9 (default auto-detect, fallback v8)',
            '  version: "v9"',
            '  batch_size: 1000',
            '  flush_dur: "5s"',
            '  # auth:',
            '  #   type: basic',
            '  #   username: "elastic"',
            '  #   password: "password"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (outputType === 'clickhouse' && !fullText.includes('clickhouse:')) {
        suggestions.push({
          label: 'clickhouse',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'ClickHouse output configuration section with auth and TLS example',
          insertText: [
            'clickhouse:',
            '  hosts:',
            '    - "http://localhost:8123"',
            '  database: "default"',
            '  table: "table_name"',
            '  batch_size: 1000',
            '  flush_dur: "3s"',
            '  # auth:',
            '  #   username: "default"',
            '  #   password: "password"',
            '  # tls:',
            '  #   enable: false',
            '  #   insecure_skip_verify: false',
            '  #   ca_file: "/path/to/ca.pem"',
            '  #   cert_file: "/path/to/client-cert.pem"',
            '  #   key_file: "/path/to/client-key.pem"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
      
      if (outputType === 'aliyun_sls' && !fullText.includes('aliyun_sls:')) {
        suggestions.push({
          label: 'aliyun_sls',
          kind: monaco.languages.CompletionItemKind.Module,
          documentation: 'Aliyun SLS output configuration section',
          insertText: [
            'aliyun_sls:',
            '  endpoint: "cn-beijing.log.aliyuncs.com"',
            '  access_key_id: "YOUR_ACCESS_KEY_ID"',
            '  access_key_secret: "YOUR_ACCESS_KEY_SECRET"',
            '  project: "project-name"',
            '  logstore: "logstore-name"'
          ].join('\n'),
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range: range
        });
      }
    }
  }
  
  // Kafka配置段内部 (supports all kafka types)
  else if (context.currentSection === 'kafka') {
    const kafkaKeys = [
      { key: 'brokers', desc: 'Kafka broker addresses' },
      { key: 'topic', desc: 'Kafka topic name' },
      { key: 'key', desc: 'Partition key for Kafka messages' },
      { key: 'compression', desc: 'Message compression type' },
      { key: 'sasl', desc: 'SASL authentication configuration' },
      { key: 'tls', desc: 'TLS configuration' },
      { key: 'idempotent', desc: 'Enable idempotent write (default true). Set false to avoid IdempotentWrite ACL.' }
    ];
    
    kafkaKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // Elasticsearch配置段内部
  else if (context.currentSection === 'elasticsearch') {
    const esKeys = [
      { key: 'hosts', desc: 'Elasticsearch cluster hosts' },
      { key: 'index', desc: 'Elasticsearch index name' },
      { key: 'batch_size', desc: 'Batch size for bulk operations' },
      { key: 'flush_dur', desc: 'Flush duration for batching' },
      { key: 'auth', desc: 'Authentication configuration (basic, api_key, bearer)' }
    ];
    
    esKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // ES Auth配置段内部
  else if (context.currentSection === 'auth' && context.parentSection === 'elasticsearch') {
    const authKeys = [
      { key: 'type', desc: 'Authentication type: basic, api_key, bearer' },
      { key: 'username', desc: 'Username for basic authentication' },
      { key: 'password', desc: 'Password for basic authentication' },
      { key: 'api_key', desc: 'API key for api_key authentication' },
      { key: 'token', desc: 'Bearer token for bearer authentication' }
    ];
    
    authKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // ClickHouse配置段内部
  else if (context.currentSection === 'clickhouse') {
    const chKeys = [
      { key: 'hosts', desc: 'ClickHouse HTTP endpoint addresses (e.g. http://localhost:8123)' },
      { key: 'database', desc: 'ClickHouse database name' },
      { key: 'table', desc: 'ClickHouse table name' },
      { key: 'batch_size', desc: 'Batch size for bulk inserts (default: 1000)' },
      { key: 'flush_dur', desc: 'Flush duration for batching (default: 3s)' },
      { key: 'auth', desc: 'Authentication configuration (username/password)' },
      { key: 'tls', desc: 'TLS configuration' }
    ];
    
    chKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // ClickHouse Auth配置段内部
  else if (context.currentSection === 'auth' && context.parentSection === 'clickhouse') {
    const chAuthKeys = [
      { key: 'username', desc: 'ClickHouse username (default: "default")' },
      { key: 'password', desc: 'ClickHouse password' }
    ];
    
    chAuthKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // TLS配置段内部
  else if (context.currentSection === 'tls') {
    const tlsKeys = [
      { key: 'cert_path', desc: 'Path to client certificate file' },
      { key: 'key_path', desc: 'Path to client private key file' },
      { key: 'ca_file_path', desc: 'Path to CA certificate file' },
      { key: 'skip_verify', desc: 'Skip TLS verification' }
    ];
    
    tlsKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // Aliyun SLS配置段内部
  else if (context.currentSection === 'aliyun_sls') {
    const slsKeys = [
      { key: 'endpoint', desc: 'SLS service endpoint' },
      { key: 'access_key_id', desc: 'Access key ID' },
      { key: 'access_key_secret', desc: 'Access key secret' },
      { key: 'project', desc: 'SLS project name' },
      { key: 'logstore', desc: 'SLS logstore name' }
    ];
    
    slsKeys.forEach(item => {
      if (!fullText.includes(`${item.key}:`) && !suggestions.some(s => s.label === item.key)) {
        suggestions.push({
          label: item.key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: item.desc,
          insertText: `${item.key}:`,
          range: range
        });
      }
    });
  }
  
  // Remove name/enable suggestions (not needed)
  return { suggestions };
}

// 默认Output补全
function getDefaultOutputCompletions(fullText, context, range) {
  const suggestions = [];
  
  // 完整配置模板
  if (!fullText.includes('type:')) {
    suggestions.push(
      {
        label: 'Kafka Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Kafka output configuration',
        insertText: [
          'type: kafka',
          'kafka:',
          '  brokers:',
          '    - "localhost:9092"',
          '  topic: "topic-name"',
          '  key: "key-field"',
          '  compression: "none"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Elasticsearch Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Elasticsearch output configuration with auth example',
        insertText: [
          'type: elasticsearch',
          'elasticsearch:',
          '  hosts:',
          '    - "http://localhost:9200"',
          '  index: "index-name"',
          '  batch_size: 1000',
          '  flush_dur: "5s"',
          '  # Uncomment below for authentication',
          '  # auth:',
          '  #   type: basic  # or api_key, bearer',
          '  #   username: "elastic"',
          '  #   password: "password"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Azure Event Hubs Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Azure Event Hubs (Kafka) output configuration',
        insertText: [
          'type: kafka_azure',
          'kafka:',
          '  brokers:',
          '    - "namespace.servicebus.windows.net:9093"',
          '  topic: "topic-name"',
          '  key: "key-field"',
          '  compression: "none"',
          '  sasl:',
          '    enable: true',
          '    mechanism: "plain"',
          '    username: "$ConnectionString"',
          '    password: "Endpoint=sb://namespace.servicebus.windows.net/;SharedAccessKeyName=..."'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'AWS MSK Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete AWS MSK (Kafka) output configuration',
        insertText: [
          'type: kafka_aws',
          'kafka:',
          '  brokers:',
          '    - "b-1.cluster.kafka.region.amazonaws.com:9092"',
          '  topic: "topic-name"',
          '  key: "key-field"',
          '  compression: "none"',
          '  sasl:',
          '    enable: true',
          '    mechanism: "scram-sha-512"',
          '    username: "username"',
          '    password: "password"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Aliyun SLS Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Complete Aliyun SLS output configuration',
        insertText: [
          'type: aliyun_sls',
          'aliyun_sls:',
          '  endpoint: "cn-beijing.log.aliyuncs.com"',
          '  access_key_id: "YOUR_ACCESS_KEY_ID"',
          '  access_key_secret: "YOUR_ACCESS_KEY_SECRET"',
          '  project: "project-name"',
          '  logstore: "logstore-name"'
        ].join('\n'),
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      },
      {
        label: 'Print Output Template',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Simple print output for debugging',
        insertText: 'type: print',
        range: range
      }
    );
  }
  
  return { suggestions };
}

// Project组件自动补全
function getProjectCompletions(fullText, lineText, range, position) {
  const suggestions = [];
  
  if (!fullText.includes('content:')) {
    suggestions.push({
      label: 'content',
      kind: monaco.languages.CompletionItemKind.Property,
      documentation: 'Project data flow definition',
      insertText: [
        'content: |',
        '  INPUT.input-name -> OUTPUT.output-name'
      ].join('\n'),
      insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
      range: range
    });
  }
  
  const result = { suggestions };
  return result;
}



// Project flow completions
function getProjectFlowCompletions(fullText, lineText, range, position) {
  
  const suggestions = [];
  
  // Get the word at current cursor position
  const currentWord = getCurrentWord(lineText, position.column);
  

  
  // Detect current input context
  if (currentWord.includes('.')) {
    // User has already entered a prefix, such as "INPUT.", "OUTPUT.", "RULESET."
    const [prefix, partial] = currentWord.split('.');
    const partialLower = (partial || '').toLowerCase();
    
    // When a specific prefix is detected, only process suggestions for that prefix, don't add other prefix suggestions
    

    
                if (prefix === 'INPUT') {
        // Calculate the correct range, only replace the part after the dot
        const dotIndex = currentWord.indexOf('.');
        const replaceRange = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: position.column - (currentWord.length - dotIndex - 1),
          endColumn: position.column
        };
        
        if (inputComponents.value.length > 0) {
          // Suggest all INPUT components (including those with temporary versions)
          inputComponents.value.forEach(input => {
            if ((!partial || input.id.toLowerCase().includes(partialLower)) && 
                !suggestions.some(s => s.label === input.id)) {
              suggestions.push({
                label: input.id,
                kind: monaco.languages.CompletionItemKind.Reference,
                documentation: `Input component: ${input.id}`,
                insertText: input.id,
                range: replaceRange
              });
            }
          });
        } else {
          // If no input components, add a hint
          suggestions.push({
            label: 'No input components available',
            kind: monaco.languages.CompletionItemKind.Text,
            documentation: 'No input components found. Please create input components first.',
            insertText: '',
            range: replaceRange
          });
        }
        
        // After processing INPUT components, return directly without processing other logic
        return { suggestions };
        
      } else if (prefix === 'RULESET') {
        // 计算正确的range，只替换点号后面的部分
        const dotIndex = currentWord.indexOf('.');
        const replaceRange = {
          startLineNumber: position.lineNumber,
          endLineNumber: position.lineNumber,
          startColumn: position.column - (currentWord.length - dotIndex - 1),
          endColumn: position.column
        };
        

        
        if (rulesetComponents.value.length > 0) {
          // Suggest all RULESET components (including those with temporary versions)
          rulesetComponents.value.forEach(ruleset => {
            if ((!partial || ruleset.id.toLowerCase().includes(partialLower)) && 
                !suggestions.some(s => s.label === ruleset.id)) {
              suggestions.push({
                label: ruleset.id,
                kind: monaco.languages.CompletionItemKind.Reference,
                documentation: `Ruleset component: ${ruleset.id}`,
                insertText: ruleset.id,
                range: replaceRange
              });
            }
          });
        } else {
          // If no ruleset components, add a hint
          suggestions.push({
            label: 'No ruleset components available',
            kind: monaco.languages.CompletionItemKind.Text,
            documentation: 'No ruleset components found. Please create ruleset components first.',
            insertText: '',
            range: replaceRange
          });
        }
        
        // After processing RULESET components, return directly
        return { suggestions };
      
    } else if (prefix === 'OUTPUT') {
      const dotIndex = currentWord.indexOf('.');
      const replaceRange = {
        startLineNumber: position.lineNumber,
        endLineNumber: position.lineNumber,
        startColumn: position.column - (currentWord.length - dotIndex - 1),
        endColumn: position.column
      };
      
      if (outputComponents.value.length > 0) {
        outputComponents.value.forEach(output => {
          const matches = !partial || output.id.toLowerCase().includes(partialLower);
          const alreadyExists = suggestions.some(s => s.label === output.id);
          if (matches && !alreadyExists) {
            suggestions.push({
              label: output.id,
              kind: monaco.languages.CompletionItemKind.Reference,
              documentation: `Output component: ${output.id}`,
              insertText: output.id,
              range: replaceRange
            });
          }
        });
      } else {
        suggestions.push({
          label: 'No output components available',
          kind: monaco.languages.CompletionItemKind.Text,
          documentation: 'No output components found. Please create output components first.',
          insertText: '',
          range: replaceRange
        });
      }
      return { suggestions };

    } else if (prefix === 'AGENT') {
      const dotIndex = currentWord.indexOf('.');
      const replaceRange = {
        startLineNumber: position.lineNumber,
        endLineNumber: position.lineNumber,
        startColumn: position.column - (currentWord.length - dotIndex - 1),
        endColumn: position.column
      };
      
      if (agentComponents.value.length > 0) {
        agentComponents.value.forEach(ag => {
          const matches = !partial || ag.id.toLowerCase().includes(partialLower);
          const alreadyExists = suggestions.some(s => s.label === ag.id);
          if (matches && !alreadyExists) {
            suggestions.push({
              label: ag.id,
              kind: monaco.languages.CompletionItemKind.Reference,
              documentation: `Agent component: ${ag.id}` + (ag.model ? ` (model: ${ag.model})` : ''),
              insertText: ag.id,
              range: replaceRange
            });
          }
        });
      } else {
        suggestions.push({
          label: 'No agent components available',
          kind: monaco.languages.CompletionItemKind.Text,
          documentation: 'No agent components found. Please create agent components first.',
          insertText: '',
          range: replaceRange
        });
      }
      return { suggestions };
    }
    
    // If no matching prefix, return empty suggestions
    return { suggestions: [] };
    
  } else {
    // User hasn't entered a prefix yet, provide prefix suggestions based on context
    const suggestionsMap = new Map();

    // Manage all prefix suggestions uniformly, ensure no duplicates
    const addSuggestion = (label, kind, doc, insertText, sortText = null) => {
      if (!suggestionsMap.has(label)) {
        suggestionsMap.set(label, {
          label,
          kind,
          documentation: doc,
          insertText,
          range,
          sortText
        });
      }
    };

    // Determine which suggestions to provide based on context
    const arrowIndex = lineText.lastIndexOf('->');
    const isAfterArrow = arrowIndex !== -1 && position.column > arrowIndex + 2;
    const hasCompleteComponentRef = /\b(INPUT|RULESET|OUTPUT|AGENT)\.\w+/.test(lineText);
    const isLineBeginning = lineText.trim() === '';

    if (isAfterArrow) {
      addSuggestion('RULESET', monaco.languages.CompletionItemKind.Module, 'Ruleset component reference', 'RULESET', '1_ruleset');
      if (llmAvailable.value) {
        addSuggestion('AGENT', monaco.languages.CompletionItemKind.Module, 'Agent component reference (LLM processing)', 'AGENT', '2_agent');
      }
      addSuggestion('OUTPUT', monaco.languages.CompletionItemKind.Module, 'Output component reference', 'OUTPUT', '3_output');
    } else if (hasCompleteComponentRef) {
      addSuggestion('->', monaco.languages.CompletionItemKind.Operator, 'Flow operator', '-> ', '0_arrow');
    } else if (isLineBeginning) {
      addSuggestion('INPUT', monaco.languages.CompletionItemKind.Module, 'Input component reference', 'INPUT', '1_input');
      addSuggestion('RULESET', monaco.languages.CompletionItemKind.Module, 'Ruleset component reference', 'RULESET', '2_ruleset');
      if (llmAvailable.value) {
        addSuggestion('AGENT', monaco.languages.CompletionItemKind.Module, 'Agent component reference (LLM processing)', 'AGENT', '3_agent');
      }
    }

    // Convert Map suggestions to array and sort by sortText
    const suggestionsArray = Array.from(suggestionsMap.values());
    suggestionsArray.sort((a, b) => {
      const sortA = a.sortText || '9_' + a.label;
      const sortB = b.sortText || '9_' + b.label;
      return sortA.localeCompare(sortB);
    });
    
    suggestions.push(...suggestionsArray);
  }
  
  // Final deduplication
  const finalSuggestions = [];
  const seenLabels = new Set();
  
  suggestions.forEach(suggestion => {
    if (suggestion && suggestion.label) {
      const label = suggestion.label.toString().trim();
      if (!seenLabels.has(label)) {
        seenLabels.add(label);
        finalSuggestions.push(suggestion);
      }
    }
  });
  
  return { suggestions: finalSuggestions };
}

// Agent YAML completions — skills list + tools list
function getAgentCompletions(fullText, lineText, range, position) {
  const suggestions = [];
  const trimmedLine = lineText.trim();

  // Detect if we're inside a skills list (line starts with "- " under skills:)
  const inSkillsList = /^\s*skills:\s*$/.test(fullText.split('\n').slice(0, position.lineNumber).reverse().find(l => /^\s*skills:/.test(l)) || '')
    || (() => {
      const lines = fullText.split('\n');
      for (let i = position.lineNumber - 2; i >= 0; i--) {
        const l = lines[i];
        if (/^\s*skills:/.test(l)) return true;
        if (/^\S/.test(l) && !/^\s*-/.test(l) && l.trim() !== '') return false;
      }
      return false;
    })();

  // Detect if we're inside a tools list
  const inToolsList = (() => {
    const lines = fullText.split('\n');
    for (let i = position.lineNumber - 2; i >= 0; i--) {
      const l = lines[i];
      if (/^\s*tools:/.test(l)) return true;
      if (/^\S/.test(l) && !/^\s*-/.test(l) && l.trim() !== '') return false;
    }
    return false;
  })();

  if (inSkillsList && (trimmedLine === '-' || trimmedLine === '- ' || trimmedLine.startsWith('- '))) {
    // Suggest available skill component IDs
    const partial = trimmedLine.replace(/^-\s*/, '').toLowerCase();
    skillComponents.value.forEach(sk => {
      if (!partial || sk.id.toLowerCase().includes(partial)) {
        suggestions.push({
          label: sk.id,
          kind: monaco.languages.CompletionItemKind.Reference,
          documentation: `Skill: ${sk.id}` + (sk.type ? ` (${sk.type})` : ''),
          insertText: sk.id,
          range
        });
      }
    });
    if (suggestions.length === 0) {
      suggestions.push({
        label: 'No skills available',
        kind: monaco.languages.CompletionItemKind.Text,
        documentation: 'Create skill components first, then reference them here.',
        insertText: '',
        range
      });
    }
    return { suggestions };
  }

  if (inToolsList && (trimmedLine === '-' || trimmedLine === '- ' || trimmedLine.startsWith('- '))) {
    // Suggest available plugin names as tools
    const partial = trimmedLine.replace(/^-\s*/, '').toLowerCase();
    pluginComponents.value.forEach(p => {
      if (!partial || p.id.toLowerCase().includes(partial)) {
        suggestions.push({
          label: p.id,
          kind: monaco.languages.CompletionItemKind.Function,
          documentation: `Plugin tool: ${p.id}`,
          insertText: p.id,
          range
        });
      }
    });
    return { suggestions };
  }

  // Top-level key completions for agent YAML
  if (/^\s*$/.test(trimmedLine) || /^\w/.test(trimmedLine)) {
    const existingKeys = fullText.split('\n')
      .map(l => l.match(/^(\w[\w_]*):/))
      .filter(Boolean)
      .map(m => m[1]);

    const agentKeys = [
      { key: 'model', doc: 'LLM model name (e.g. gpt-6-luna)', snippet: 'model: ' },
      { key: 'temperature', doc: 'LLM temperature (0-1)', snippet: 'temperature: 0.3' },
      { key: 'max_tokens', doc: 'Max tokens per LLM response', snippet: 'max_tokens: 4096' },
      { key: 'token_limit_param', doc: 'API field for max_tokens: max_tokens | max_completion_tokens | auto', snippet: 'token_limit_param: auto' },
      { key: 'system_prompt', doc: 'System prompt for the agent', snippet: 'system_prompt: |\n  ' },
      { key: 'skills', doc: 'List of skill component IDs', snippet: 'skills:\n  - ' },
      { key: 'tools', doc: 'Plugin tools: "all" or list of plugin names', snippet: 'tools: all' },
      { key: 'max_rounds', doc: 'Max ReAct loop rounds per message (default: 5)', snippet: 'max_rounds: 5' },
      { key: 'timeout', doc: 'Per-message processing timeout (default: 30s)', snippet: 'timeout: 30s' },
      { key: 'concurrency', doc: 'Maximum events processed in parallel by each Agent node (default: 1). Higher values allow out-of-order output.', snippet: 'concurrency: 1' },
      { key: 'reasoning_mode', doc: 'Reasoning toggle: disabled | enabled | auto', snippet: 'reasoning_mode: disabled' },
      { key: 'reasoning_budget_tokens', doc: 'Optional reasoning token budget', snippet: 'reasoning_budget_tokens: 2048' },
      { key: 'memory_notes', doc: 'Long-term guidance merged into system prompt', snippet: 'memory_notes:\n  - ' },
    ];

    agentKeys.forEach(({ key, doc, snippet }) => {
      if (!existingKeys.includes(key)) {
        suggestions.push({
          label: key,
          kind: monaco.languages.CompletionItemKind.Property,
          documentation: doc,
          insertText: snippet,
          insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
          range
        });
      }
    });
  }

  // "tools:" value completion — suggest "all"
  if (/^\s*tools:\s*/.test(lineText)) {
    suggestions.push({
      label: 'all',
      kind: monaco.languages.CompletionItemKind.Keyword,
      documentation: 'Use all available plugins as tools',
      insertText: 'all',
      range
    });
  }

  // token_limit_param value completion
  if (/^\s*token_limit_param:\s*/.test(lineText)) {
    [
      { value: 'max_tokens', doc: 'Classic OpenAI-compatible APIs' },
      { value: 'max_completion_tokens', doc: 'GPT-6, GPT-5, GPT-4.1 and OpenAI o-series' },
      { value: 'auto', doc: 'Pick from model name heuristics' },
    ].forEach(({ value, doc }) => {
      suggestions.push({
        label: value,
        kind: monaco.languages.CompletionItemKind.EnumMember,
        documentation: doc,
        insertText: value,
        range
      });
    });
  }

  // reasoning_mode value completion
  if (/^\s*reasoning_mode:\s*/.test(lineText)) {
    [
      { value: 'disabled', doc: 'Never send provider-specific reasoning params (default)' },
      { value: 'enabled', doc: 'Always send reasoning params for supported models' },
      { value: 'auto', doc: 'Enable based on model name heuristics' },
    ].forEach(({ value, doc }) => {
      suggestions.push({
        label: value,
        kind: monaco.languages.CompletionItemKind.EnumMember,
        documentation: doc,
        insertText: value,
        range
      });
    });
  }

  return { suggestions };
}

// 获取当前光标位置的单词
function getCurrentWord(lineText, column) {
  const beforeCursor = lineText.substring(0, column - 1);
  const afterCursor = lineText.substring(column - 1);
  
  // Find word boundaries, special handling for component reference format (like INPUT.component_name)
  const wordStart = Math.max(
    beforeCursor.lastIndexOf(' '),
    beforeCursor.lastIndexOf('\t'),
    beforeCursor.lastIndexOf('|'),
    beforeCursor.lastIndexOf('>'),
    beforeCursor.lastIndexOf('-'),
    0  // Ensure it's not negative
  ) + 1;
  
  // For afterCursor, need to find the next separator, but preserve complete component reference
  const wordEnd = afterCursor.search(/[\s\t|>-]/) === -1 ? afterCursor.length : afterCursor.search(/[\s\t|>-]/);
  
  const word = beforeCursor.substring(wordStart) + afterCursor.substring(0, wordEnd);
  
  return word;
}

// Ruleset XML intelligent completions
function getRulesetXmlCompletions(fullText, lineText, range, position) {
  // Parse current XML context
  const context = parseXmlContext(fullText, position.lineNumber, position.column);
  
  // Provide accurate completions based on different contexts, avoid duplicates
  let result;
  if (context.isInAttributeValue) {
    result = getXmlAttributeValueCompletions(context, range);
  } else if (context.isInAttributeName) {
    result = getXmlAttributeNameCompletions(context, range);
  } else if (context.isInTagName) {
    result = getXmlTagNameCompletions(context, range, fullText);
  } else if (context.isInTagContent) {
    result = getXmlTagContentCompletions(context, range, fullText);
  } else {
    // Default case - return empty suggestions
    result = { suggestions: [] };
  }
  
  return result;
}

// Parse XML context - 超级简化版本
function parseXmlContext(fullText, lineNumber, column) {
  const lines = fullText.split('\n');
  const currentLine = lines[lineNumber - 1] || '';
  const beforeCursor = currentLine.substring(0, column - 1);
  
  const context = {
    currentLine,
    beforeCursor,
    isInAttributeName: false,
    isInAttributeValue: false,
    isInTagName: false,
    isInTagContent: false,
    currentTag: '',
    currentAttribute: '',
    parentTags: []
  };
  
  // 1. 检查当前行开头的标签名
  const lineTagMatch = currentLine.match(/^\s*<(\w+)/);
  if (lineTagMatch) {
    context.currentTag = lineTagMatch[1];
  }
  
  // 2. 检查光标是否在引号内（属性值）
  let inQuotes = false;
  let quoteChar = '';
  let attributeName = '';
  let hasTagEnd = false;
  
  // 简单计算：从行开始到光标位置，计算引号数量
  for (let i = 0; i < beforeCursor.length; i++) {
    const char = beforeCursor[i];
    if ((char === '"' || char === "'") && !inQuotes) {
      // 开始引号
      inQuotes = true;
      quoteChar = char;
      // 往前找属性名
      const beforeQuote = beforeCursor.substring(0, i);
      const attrMatch = beforeQuote.match(/(\w+)\s*=\s*$/);
      if (attrMatch) {
        attributeName = attrMatch[1];
      }
    } else if (char === quoteChar && inQuotes) {
      // 结束引号
      inQuotes = false;
      quoteChar = '';
      attributeName = '';
    } else if (char === '>' && !inQuotes) {
      hasTagEnd = true;
    }
  }
  
  if (inQuotes) {
    // 在引号内 = 属性值
    context.isInAttributeValue = true;
    context.currentAttribute = attributeName;
  } else {
    // 不在引号内
    // 检查是否在输入标签名
    if (beforeCursor.match(/<[a-zA-Z]*$/)) {
      // 光标前是 < 加可选的字母（可能正在输入标签名）
      context.isInTagName = true;
    } else if (beforeCursor.includes('<') && !hasTagEnd) {
      // 在未完成的标签内
      if (beforeCursor.includes(' ')) {
        // 有空格，说明在属性区域
        context.isInAttributeName = true;
      } else {
        // 没有空格，还在标签名
        context.isInTagName = true;
      }
    } else {
      // 在标签内容中
      context.isInTagContent = true;
    }
  }
  
  // Get parent tags - improved version, more accurately identify current context
  const beforeLines = lines.slice(0, lineNumber - 1).join('\n') + '\n' + beforeCursor;
  context.parentTags = getParentTags(beforeLines);
  
  // Special handling: if user is typing tag name (like <c), we need to determine parent tag
  if (context.isInTagName && beforeCursor.match(/<[a-zA-Z]*$/)) {
    // User is typing tag name, we need to find the nearest unclosed tag as parent
    const beforeCurrentLine = lines.slice(0, lineNumber - 1).join('\n');
    const parentTagsBeforeLine = getParentTags(beforeCurrentLine);
    context.parentTags = parentTagsBeforeLine;
  }
  
  return context;
}

// 获取父标签层级
function getParentTags(textBeforeCursor) {
  const tags = [];
  const tagRegex = /<\/?(\w+)(?:"[^"]*"|'[^']*'|[^"'<>])*>/g;
  let match;
  
  while ((match = tagRegex.exec(textBeforeCursor)) !== null) {
    const isClosing = match[0].startsWith('</');
    const tagName = match[1];
    
    if (isClosing) {
      // 移除最后一个同名标签
      for (let i = tags.length - 1; i >= 0; i--) {
        if (tags[i] === tagName) {
          tags.splice(i, 1);
          break;
        }
      }
    } else if (!match[0].endsWith('/>')) {
      // 添加开启标签，自闭合标签不进入父级堆栈
      tags.push(tagName);
    }
  }
  
  return tags;
}

// 属性值补全
function getXmlAttributeValueCompletions(context, range) {
  const suggestions = [];
  
  // check或node标签的type属性（支持新的check语法）
  if ((context.currentTag === 'check' || context.currentTag === 'node') && context.currentAttribute === 'type') {
    const checkTypes = [
      { value: 'REGEX', description: 'Regular expression match' },
      { value: 'EQU', description: 'Equal comparison (case insensitive)' },
      { value: 'NEQ', description: 'Not equal comparison (case insensitive)' },
      { value: 'INCL', description: 'Include check' },
      { value: 'NI', description: 'Not include check' },
      { value: 'START', description: 'Starts with check' },
      { value: 'END', description: 'Ends with check' },
      { value: 'NSTART', description: 'Not starts with' },
      { value: 'NEND', description: 'Not ends with' },
      { value: 'NCS_EQU', description: 'Case-insensitive equal' },
      { value: 'NCS_NEQ', description: 'Case-insensitive not equal' },
      { value: 'NCS_INCL', description: 'Case-insensitive include' },
      { value: 'NCS_NI', description: 'Case-insensitive not include' },
      { value: 'NCS_START', description: 'Case-insensitive starts with' },
      { value: 'NCS_END', description: 'Case-insensitive ends with' },
      { value: 'NCS_NSTART', description: 'Case-insensitive not starts with' },
      { value: 'NCS_NEND', description: 'Case-insensitive not ends with' },
      { value: 'MT', description: 'More than (greater than)' },
      { value: 'LT', description: 'Less than' },
      { value: 'ISNULL', description: 'Is null check' },
      { value: 'NOTNULL', description: 'Is not null check' },
      { value: 'PLUGIN', description: 'Plugin function call' }
    ];
    
    checkTypes.forEach(type => {
      if (!suggestions.some(s => s.label === type.value)) {
        suggestions.push({
          label: type.value,
          kind: monaco.languages.CompletionItemKind.EnumMember,
          documentation: type.description,
          insertText: type.value,
          range: range
        });
      }
    });
  }
  
  // check或node标签的logic属性
  else if ((context.currentTag === 'check' || context.currentTag === 'node') && context.currentAttribute === 'logic') {
    suggestions.push(
      { label: 'AND', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Logical AND operation', insertText: 'AND', range: range },
      { label: 'OR', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Logical OR operation', insertText: 'OR', range: range }
    );
  }
  
  // threshold标签的count_type属性
  else if (context.currentTag === 'threshold' && context.currentAttribute === 'count_type') {
    suggestions.push(
      { label: 'SUM', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Sum aggregation', insertText: 'SUM', range: range },
      { label: 'CLASSIFY', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Classification aggregation', insertText: 'CLASSIFY', range: range }
    );
  }
  
  // threshold或root标签的local_cache/type属性
  else if ((context.currentTag === 'threshold' && context.currentAttribute === 'local_cache') ||
           (context.currentTag === 'root' && context.currentAttribute === 'type')) {
    if (context.currentAttribute === 'local_cache') {
      suggestions.push(
        { label: 'true', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Enable local cache', insertText: 'true', range: range },
        { label: 'false', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Disable local cache', insertText: 'false', range: range }
      );
    } else if (context.currentAttribute === 'type') {
      suggestions.push(
        { label: 'DETECTION', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Detection ruleset type', insertText: 'DETECTION', range: range },
        			{ label: 'EXCLUDE', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Exclude ruleset type', insertText: 'EXCLUDE', range: range }
      );
    }
  }
  
  // append标签的type属性
  else if (context.currentTag === 'append' && context.currentAttribute === 'type') {
    suggestions.push(
      { label: 'PLUGIN', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Plugin-based append', insertText: 'PLUGIN', range: range }
    );
  }

  else if (context.currentTag === 'modify' && context.currentAttribute === 'type') {
    suggestions.push(
      { label: 'PLUGIN', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Plugin-based modify', insertText: 'PLUGIN', range: range }
    );
  }

  else if (context.currentTag === 'iterator' && context.currentAttribute === 'type') {
    suggestions.push(
      { label: 'ALL', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Return true if all elements are true', insertText: 'ALL', range: range },
      { label: 'ANY', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Return true if any element is true', insertText: 'ANY', range: range }
    );
  }
  else if (context.currentTag === 'iterator' && context.currentAttribute === 'variable') {
    const vars = [
      { value: 'it', desc: 'Iterator variable (recommended default)' },
      { value: 'item', desc: 'Iterator variable (alias)' },
      { value: 'proc', desc: 'Common: process object iterator' },
      { value: '_ip', desc: 'Common: IP string iterator' }
    ];
    vars.forEach(v => {
      if (!suggestions.some(s => s.label === v.value)) {
        suggestions.push({
          label: v.value,
          kind: monaco.languages.CompletionItemKind.Variable,
          documentation: v.desc,
          insertText: v.value,
          range: range
        });
      }
    });
  }
  
  // 时间范围建议 (threshold range属性)
  else if (context.currentTag === 'threshold' && context.currentAttribute === 'range') {
    const timeRanges = ['30s', '1m', '5m', '10m', '30m', '1h', '6h', '12h', '1d'];
    timeRanges.forEach(time => {
      if (!suggestions.some(s => s.label === time)) {
        suggestions.push({
          label: time,
          kind: monaco.languages.CompletionItemKind.Value,
          documentation: `Time range: ${time}`,
          insertText: time,
          range: range
        });
      }
    });
  }
  
  // append field attribute inside <event> - suggest _@ prefix for sequence context
  else if (context.currentTag === 'append' && context.currentAttribute === 'field' &&
           context.parentTags.includes('event')) {
    suggestions.push({
      label: '_@key',
      kind: monaco.languages.CompletionItemKind.Reference,
      documentation: 'Write to sequence context — saves a value that later events can read with _@key in their <check> values. Use dot notation for nested keys (e.g. _@file.current)',
      insertText: '_@',
      range: range,
      sortText: '00_seq_ctx'
    });
    // Also provide regular field suggestions
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Sample data field: ${field}`,
            insertText: field,
            range: range,
            sortText: `1_${field}`
          });
        }
      });
    }
  }

  else if (context.currentTag === 'mask' && context.currentAttribute === 'field') {
    const attribute = context.beforeCursor.match(/\bfield\s*=\s*(["'])(.*)$/);
    const valueRange = {
      ...range,
      startColumn: context.beforeCursor.length + 1 - (attribute?.[2].length ?? 0)
    };
    const xmlEntities = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&apos;' };
    dynamicFieldKeys.value.forEach(field => {
      if (/(?<!\\)\.#_?\d+(?:\.|$)/.test(field)) return;
      suggestions.push({
        label: field,
        kind: monaco.languages.CompletionItemKind.Field,
        documentation: 'Sample data field path',
        insertText: field.replace(/[&<>"']/g, char => xmlEntities[char]),
        range: valueRange
      });
    });
  }

  // Field name suggestions (common fields + dynamic fields from sample data)
  // Handle multiple field-related attributes
  else if (context.currentAttribute === 'field' || 
           context.currentAttribute === 'count_field') {
    // Add dynamic fields from sample data first (higher priority)
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Sample data field: ${field}`,
            insertText: field,
            range: range,
            sortText: `0_${field}` // Higher priority than common fields
          });
        }
      });
    }
    // Iterator context hints for field references
    if (context.parentTags && context.parentTags.includes('iterator')) {
      const iteratorFieldHints = [
        { label: 'it', doc: 'Use iterator variable directly (primitive array)' },
        { label: 'it.value', doc: 'Access property on iterator variable (object array)' },
        { label: 'item', doc: 'Alternative iterator variable' },
        { label: 'item.value', doc: 'Access property on alternative variable' }
      ];
      iteratorFieldHints.forEach(h => {
        if (!suggestions.some(s => s.label === h.label)) {
          suggestions.push({
            label: h.label,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: h.doc,
            insertText: h.label,
            range: range,
            sortText: `00_${h.label}`
          });
        }
      });
    }
  }
  
  // sequence within attribute - time window suggestions
  else if (context.currentTag === 'sequence' && context.currentAttribute === 'within') {
    const timeRanges = ['30s', '1m', '2m', '5m', '10m', '15m', '30m', '1h', '6h', '12h', '1d'];
    timeRanges.forEach(time => {
      if (!suggestions.some(s => s.label === time)) {
        suggestions.push({
          label: time,
          kind: monaco.languages.CompletionItemKind.Value,
          documentation: `Time window: ${time}`,
          insertText: time,
          range: range
        });
      }
    });
  }

  // sequence local_cache attribute
  else if ((context.currentTag === 'sequence') && context.currentAttribute === 'local_cache') {
    suggestions.push(
      { label: 'true', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Use local Ristretto cache (single-node, high performance)', insertText: 'true', range: range },
      { label: 'false', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Use Redis for distributed state (default)', insertText: 'false', range: range }
    );
  }

  // sequence compress attribute
  else if ((context.currentTag === 'sequence') && context.currentAttribute === 'compress') {
    suggestions.push(
      { label: 'true', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'Enable zstd compression for Redis state (saves memory, adds CPU cost)', insertText: 'true', range: range },
      { label: 'false', kind: monaco.languages.CompletionItemKind.EnumMember, documentation: 'No compression (default, best performance)', insertText: 'false', range: range }
    );
  }

  // event event_time attribute - field name suggestions
  else if (context.currentTag === 'event' && context.currentAttribute === 'event_time') {
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Sample data field: ${field}`,
            insertText: field,
            range: range,
            sortText: `0_${field}`
          });
        }
      });
    }
    // Common timestamp field names
    const commonTimestampFields = ['timestamp', '@timestamp', 'event_time', 'time', 'created_at', 'ts'];
    commonTimestampFields.forEach(field => {
      if (!suggestions.some(s => s.label === field)) {
        suggestions.push({
          label: field,
          kind: monaco.languages.CompletionItemKind.Value,
          documentation: `Common timestamp field: ${field}`,
          insertText: field,
          range: range,
          sortText: `1_${field}`
        });
      }
    });
  }

  // group_by attribute - supports comma-separated field lists
  else if (context.currentAttribute === 'group_by') {
    // Add individual fields
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Sample data field: ${field}`,
            insertText: field,
            range: range,
            sortText: `0_${field}` // Higher priority than common fields
          });
        }
      });
      
      // Add common field combinations
      const topFields = dynamicFieldKeys.value.slice(0, 3);
      if (topFields.length >= 2) {
        suggestions.push({
          label: topFields.slice(0, 2).join(','),
          kind: monaco.languages.CompletionItemKind.Snippet,
          documentation: 'Group by top 2 fields from sample data',
          insertText: topFields.slice(0, 2).join(','),
          range: range,
          sortText: '0_combo_2'
        });
      }
      if (topFields.length >= 3) {
        suggestions.push({
          label: topFields.join(','),
          kind: monaco.languages.CompletionItemKind.Snippet,
          documentation: 'Group by top 3 fields from sample data',
          insertText: topFields.join(','),
          range: range,
          sortText: '0_combo_3'
        });
      }
    }
  }
  
  return { suggestions };
}

// 属性名补全
function getXmlAttributeNameCompletions(context, range) {
  const suggestions = [];
  
  switch (context.currentTag) {
    case 'root':
      suggestions.push(
        { label: 'type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Ruleset type', insertText: 'type="EXCLUDE"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'name', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Ruleset name', insertText: 'name="ruleset-name"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'author', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Ruleset author', insertText: 'author="name"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range }
      );
      break;
      
    case 'rule':
      suggestions.push(
        { label: 'id', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Unique rule identifier', insertText: 'id="rule-id"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'name', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Rule display name', insertText: 'name="rule-name"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },

      );
      break;
      
    case 'check':
    case 'node':
      // Generate smart field suggestion with available fields  
      let checkFieldTemplate = 'field="field-name"';
      // Prefer iterator variable if inside iterator, otherwise use dynamic field when available
      if (context.parentTags && context.parentTags.includes('iterator')) {
        checkFieldTemplate = 'field="it"';
      } else if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
        checkFieldTemplate = `field="${dynamicFieldKeys.value[0]}"`;
      }
      
      const checkAttrs = [
        { label: 'type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Check type', insertText: 'type="EQU"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Field to check', insertText: checkFieldTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'logic', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Logical operation for multiple values', insertText: 'logic="OR"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'delimiter', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Delimiter for multiple values', insertText: 'delimiter="|"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range }
      ];
      
      // 在checklist内部的check节点需要id属性
      if (context.parentTags.includes('checklist')) {
        checkAttrs.unshift({ label: 'id', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Node identifier for conditions (required in checklist)', insertText: 'id="node-id"', range: range });
      }
      
      suggestions.push(...checkAttrs);
      break;
      
    case 'checklist':
      suggestions.push(
        { label: 'condition', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Logical condition using node IDs', insertText: 'condition="a and b"', range: range }
      );
      break;
      
    case 'threshold':
      // Generate smart group_by suggestion with available fields
      let groupByTemplate = 'group_by="field1"';
      if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
        const topFields = dynamicFieldKeys.value.slice(0, 3).join(',');
        groupByTemplate = `group_by="${topFields}"`;
      }
      
      // Generate smart count_field suggestion with available fields  
      let countFieldTemplate = 'count_field="field"';
      if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
        countFieldTemplate = `count_field="${dynamicFieldKeys.value[0]}"`;
      }
      
      suggestions.push(
        { label: 'group_by', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Fields to group by', insertText: groupByTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'range', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Time range for aggregation', insertText: 'range="5m"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'count_type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Counting method', insertText: 'count_type="CLASSIFY"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'count_field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Field to count', insertText: countFieldTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'local_cache', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Use local cache', insertText: 'local_cache="true"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range }
      );
      break;
      
    case 'append':
      suggestions.push(
        { label: 'field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Name of field to append', insertText: 'field="field-name"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Append type (PLUGIN for dynamic values)', insertText: 'type="PLUGIN"', range: range }
      );
      break;
    
    case 'modify':
      suggestions.push(
        { label: 'field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Name of field to modify', insertText: 'field="field-name"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Modify type (PLUGIN for dynamic values)', insertText: 'type="PLUGIN"', range: range }
      );
      break;

    case 'mask':
      if (!/\bfield\s*=/.test(context.currentLine)) {
        suggestions.push({ label: 'field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Existing field path to redact', insertText: 'field="field_name"', range });
      }
      if (!/\bpattern\s*=/.test(context.currentLine)) {
        suggestions.push({ label: 'pattern', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Optional RE2 pattern. All matches are replaced with the tag body or [REDACTED].', insertText: 'pattern="(token=)[^&amp;\\s]+"', range });
      }
      break;

    case 'iterator':
      suggestions.push(
        { label: 'type', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Iterator type', insertText: 'type="ALL"', range: range },
        { label: 'field', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Field to iterate over', insertText: 'field="field-name"', range: range },
        { label: 'variable', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Variable name for iteration', insertText: 'variable="variable-name"', range: range }
      );
      break;

    case 'sequence': {
      // Generate smart group_by suggestion with available fields
      let seqGroupByTemplate = 'group_by="source_ip"';
      if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
        seqGroupByTemplate = `group_by="${dynamicFieldKeys.value[0]}"`;
      }
      suggestions.push(
        { label: 'within', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Time window for sequence completion (e.g., 30s, 5m, 1h, 1d)', insertText: 'within="5m"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'group_by', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Default correlation field(s) for all events (comma-separated)', insertText: seqGroupByTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'local_cache', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Use local Ristretto cache instead of Redis for state storage', insertText: 'local_cache="true"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'compress', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Enable zstd compression for Redis state storage (reduces memory at cost of CPU)', insertText: 'compress="true"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range }
      );
      break;
    }

    case 'event': {
      // Generate smart group_by and event_time suggestions
      let eventGroupByTemplate = 'group_by="field_name"';
      let eventTimeTemplate = 'event_time="timestamp"';
      if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
        eventGroupByTemplate = `group_by="${dynamicFieldKeys.value[0]}"`;
        eventTimeTemplate = `event_time="${dynamicFieldKeys.value[0]}"`;
      }
      suggestions.push(
        { label: 'id', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Unique event identifier (required, referenced in condition)', insertText: 'id="event_id"', insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'event_time', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Field containing event timestamp (optional, defaults to processing time)', insertText: eventTimeTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range },
        { label: 'group_by', kind: monaco.languages.CompletionItemKind.Property, documentation: 'Per-event correlation field(s), overrides sequence default', insertText: eventGroupByTemplate, insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet, range: range }
      );
      break;
    }
  }
  
  return { suggestions };
}

// 标签名补全
function getXmlTagNameCompletions(context, range, fullText) {
  const suggestions = [];
  const parentTag = context.parentTags[context.parentTags.length - 1];
  

  
  // 根据父标签提供精确的子标签建议
  if (!parentTag) {
    // 根级别 - 只能有root标签
    if (!fullText.includes('<root')) {
      suggestions.push({
        label: 'root',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Root element for ruleset',
        insertText: 'root author="name">\n' +
            '    <rule id="rule_id">\n' +
            '        <!-- Operations can be in any order -->\n' +
            '        <check type="EQU" field="status">active</check>\n' +
            '    \n' +
            '        <threshold group_by="user_id" range="5m">10</threshold>\n' +
            '    \n' +
            '        <checklist condition="a or b">\n' +
            '            <check id="a" type="INCL" field="message">error</check>\n' +
            '            <check id="b" type="REGEX" field="path">.*\\.log$</check>\n' +
            '        </checklist>\n' +
            '\n' +
            '        <append field="processed">true</append>\n' +
            '        <plugin>notify("alert")</plugin>\n' +
            '        <del>temp_field</del>\n' +
            '    \n' +
            '    </rule>\n' +
            '</root',
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range
      });
    }
  } else if (parentTag === 'root') {
    // root内部 - 只能有rule标签，确保只添加一次
    if (!suggestions.some(s => s.label === 'rule')) {
      suggestions.push({
        label: 'rule',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Rule definition (operations can be in any order)',
        insertText: 'rule id="rule_id" name="rule_name">\n    <check type="EQU" field="field">value</check>\n</rule',
        range: range
      });
    }
  } else if (parentTag === 'rule') {
    // rule内部 - 提供所有可能的子标签，强调可以任意顺序
    const ruleChildTags = [
      {
        label: 'check',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Standalone check condition (can be placed anywhere in rule)',
        insertText: 'check type="EQU" field="field">value</check',
        range: range,
        sortText: '1_check' // Higher priority
      },
      {
        label: 'checklist',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Checklist with conditional logic (can be placed anywhere in rule)',
        insertText: 'checklist condition="a and b">\n    <check id="a" type="EQU" field="field">value</check>\n    <check id="b" type="INCL" field="field">value</check>\n</checklist',
        range: range,
        sortText: '2_checklist'
      },
      {
        label: 'threshold',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Threshold configuration (can be placed anywhere in rule)',
        insertText: 'threshold group_by="user_id" range="5m">10</threshold',
        range: range,
        sortText: '3_threshold'
      },
      {
        label: 'append',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Append field to result (can be placed anywhere in rule)',
        insertText: 'append field="field_name">value</append',
        range: range,
        sortText: '4_append'
      },
      {
        label: 'modify',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Modify field to result (can be placed anywhere in rule)',
        insertText: 'modify field="field_name">value</modify',
        range: range,
        sortText: '4_modify'
      },
      {
        label: 'mask',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Replace an existing field with [REDACTED]. Use pattern for partial redaction.',
        insertText: 'mask field="field_name" />',
        range
      },
      {
        label: 'plugin',
        kind: monaco.languages.CompletionItemKind.Function,
        documentation: 'Plugin execution (can be placed anywhere in rule)',
        insertText: 'plugin>plugin_name()</plugin',
        range: range,
        sortText: '5_plugin'
      },
      {
        label: 'del',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Delete fields from result (can be placed anywhere in rule)',
        insertText: 'del>field</del',
        insertTextRules: monaco.languages.CompletionItemInsertTextRule.InsertAsSnippet,
        range: range,
        sortText: '6_del'
      },
      {
        label: 'iterator',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Iterator for a array field (can be placed anywhere in rule)',
        insertText: 'iterator type="ALL" field="array_field" variable="it">\n    <check type="EQU" field="it">value</check>\n</iterator',
        range: range,
        sortText: '7_iterator'
      },
      {
        label: 'sequence',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'CEP sequence detection - detect ordered patterns across multiple events within a time window',
        insertText: 'sequence within="5m" group_by="source_ip" local_cache="true">\n    <event id="login" event_time="timestamp">\n        <check type="EQU" field="event_type">login</check>\n    </event>\n    <event id="exfil" event_time="timestamp">\n        <check type="EQU" field="event_type">file_transfer</check>\n    </event>\n    <condition>login -> exfil</condition>\n</sequence',
        range: range,
        sortText: '8_sequence'
      }
    ];
    
    suggestions.push(...ruleChildTags);
  } else if (parentTag === 'checklist') {
    // checklist内部 - 只能有check或者threshold标签（注意：不是node）
    if (!suggestions.some(s => s.label === 'check')) {
      suggestions.push({
        label: 'check',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Check node within checklist (must have id attribute for condition)',
        insertText: 'check id="id" type="INCL" field="field">value</check',
        range: range
      },
      {
        label: 'threshold',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Threshold node within checklist (must have id attribute for condition)',
        insertText: 'threshold group_by="user_id" range="5m">10</threshold',
        range: range,
      }
    );
    }
  } else if (parentTag === 'iterator') {
    // iterator内部 - 只能有check或者threshold或者checklist标签
    const iteratorChildTags = [
      {
        label: 'check',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Check node within iterator',
        insertText: 'check type="EQU" field="it">value</check',
        range: range,
      },
      {
        label: 'checklist',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Checklist within iterator ',
        insertText: 'checklist condition="a and b">\n    <check id="a" type="EQU" field="field">value</check>\n    <check id="b" type="INCL" field="field">value</check>\n</checklist',
        range: range,
      },
      {
        label: 'threshold',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Threshold node within iterator',
        insertText: 'threshold group_by="user_id" range="5m">10</threshold',
        range: range,
      }
    ];
    
    suggestions.push(...iteratorChildTags);
  } else if (parentTag === 'sequence') {
    // sequence内部 - event和condition标签
    const sequenceChildTags = [
      {
        label: 'event',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Event definition within sequence (contains check/checklist/threshold)',
        insertText: 'event id="event_id" event_time="timestamp">\n    <check type="EQU" field="event_type">value</check>\n</event',
        range: range,
        sortText: '1_event'
      },
      {
        label: 'condition',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Temporal pattern expression (e.g., "a -> b", "a -> (b or c)", "a -> !b")',
        insertText: 'condition>event1 -> event2</condition',
        range: range,
        sortText: '2_condition'
      }
    ];
    suggestions.push(...sequenceChildTags);
  } else if (parentTag === 'event') {
    // event内部 - check, checklist, threshold, append标签
    const eventChildTags = [
      {
        label: 'check',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Check condition within event definition',
        insertText: 'check type="EQU" field="field">value</check',
        range: range,
        sortText: '1_check'
      },
      {
        label: 'checklist',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Checklist with conditional logic within event definition',
        insertText: 'checklist condition="a and b">\n    <check id="a" type="EQU" field="field">value</check>\n    <check id="b" type="INCL" field="field">value</check>\n</checklist',
        range: range,
        sortText: '2_checklist'
      },
      {
        label: 'threshold',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Threshold within event definition',
        insertText: 'threshold group_by="user_id" range="5m">10</threshold',
        range: range,
        sortText: '3_threshold'
      },
      {
        label: 'append',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Write to sequence context (use _@ prefix for cross-event field sharing, e.g. _@key)',
        insertText: 'append field="_@key">_$field_name</append',
        range: range,
        sortText: '4_append'
      }
    ];
    suggestions.push(...eventChildTags);
  }
  
  // If user is typing tag name but no parent tag found, provide all possible tags
  if (context.isInTagName && suggestions.length === 0) {
    suggestions.push(
      {
        label: 'check',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Check condition (can be used in rule or checklist)',
        insertText: 'check type="EQU" field="field">value</check',
        range: range,
        sortText: '1_check'
      },
      {
        label: 'checklist',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Checklist with conditional logic (supports check and threshold nodes)',
        insertText: 'checklist condition="a and b">\n    <check id="a" type="EQU" field="field">value</check>\n    <check id="b" type="INCL" field="field">value</check>\n    <threshold id="threshold_b" group_by="user_id" range="5m">10</threshold>\n</checklist',
        range: range,
        sortText: '2_checklist'
      },
      {
        label: 'threshold',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Threshold configuration',
        insertText: 'threshold group_by="user_id" range="5m">10</threshold',
        range: range,
        sortText: '3_threshold'
      },
      {
        label: 'append',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Append field to result',
        insertText: 'append field="field_name">value</append',
        range: range,
        sortText: '4_append'
      },
      {
        label: 'modify',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Modify field to result',
        insertText: 'modify field="field_name">value</modify',
        range: range,
        sortText: '4_modify'
      },
      {
        label: 'plugin',
        kind: monaco.languages.CompletionItemKind.Function,
        documentation: 'Plugin execution',
        insertText: 'plugin>plugin_name()</plugin',
        range: range,
        sortText: '5_plugin'
      },
      {
        label: 'del',
        kind: monaco.languages.CompletionItemKind.Property,
        documentation: 'Delete fields from result',
        insertText: 'del>field</del',
        range: range,
        sortText: '6_del'
      },
      {
        label: 'iterator',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'Iterator for a array field',
        insertText: 'iterator type="ALL" field="array_field" variable="it">\n    <check type="EQU" field="it">value</check>\n</iterator',
        range: range,
        sortText: '7_iterator'
      },
      {
        label: 'sequence',
        kind: monaco.languages.CompletionItemKind.Module,
        documentation: 'CEP sequence detection - detect ordered patterns across multiple events',
        insertText: 'sequence within="5m" group_by="source_ip" local_cache="true">\n    <event id="login" event_time="timestamp">\n        <check type="EQU" field="event_type">login</check>\n    </event>\n    <event id="exfil" event_time="timestamp">\n        <check type="EQU" field="event_type">file_transfer</check>\n    </event>\n    <condition>login -> exfil</condition>\n</sequence',
        range: range,
        sortText: '8_sequence'
      },
      // Note: <event> and <condition> are only valid inside <sequence>,
      // so they are NOT included in fallback completions.
      
    );
  }
  
  return { suggestions };
}

// 标签内容补全
function getXmlTagContentCompletions(context, range, fullText) {
  const suggestions = [];
  
  // Check if user is inside function parameters (parentheses)
  const functionParamInfo = checkIfInFunctionParameters(context);
  
  if (functionParamInfo.isInParams) {
    // User is editing function parameters, provide field suggestions
    addFieldSuggestionsForFunctionParams(suggestions, range, context);
    // Return early - don't show plugin functions when editing parameters
    return { suggestions };
  }
  
  // Enhanced plugin function completion with parameter information (optimized)
  // Only show plugin functions when NOT in function parameters
  if (context.currentTag === 'plugin' || 
      (context.currentTag === 'check' && fullText.includes('type="PLUGIN"')) || 
      (context.currentTag === 'node' && fullText.includes('type="PLUGIN"')) || 
      (context.currentTag === 'append' && fullText.includes('type="PLUGIN"'))||
      (context.currentTag === 'modify' && fullText.includes('type="PLUGIN"'))) {
    
    // Determine if we're in a check context (which requires bool return type)
    const isInCheckNode = (context.currentTag === 'check' || context.currentTag === 'node') && fullText.includes('type="PLUGIN"');
    
    // Use cached plugin suggestions (no async needed)
    const pluginSuggestions = getPluginSuggestions(range, isInCheckNode);
    suggestions.push(...pluginSuggestions);
    
    // Only add generic plugin templates if no real plugins exist
    const hasRealPlugins = (pluginComponents.value || []).some(plugin => !plugin.hasTemp);
    if (!hasRealPlugins) {
      suggestions.push({
        label: 'plugin_name(_$ORIDATA)',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Plugin function with original data (template)',
        insertText: 'plugin_name(_$ORIDATA)',
        range: range,
        sortText: '9_template_oridata' // Very low priority
      });
      
      suggestions.push({
        label: 'plugin_name("arg1", arg2)',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Plugin function with custom arguments (template)',
        insertText: 'plugin_name("arg1", arg2)',
        range: range,
        sortText: '9_template_custom' // Very low priority
      });
    }
  }
  
  // check或node标签的值建议
  if (context.currentTag === 'check' || context.currentTag === 'node') {
    suggestions.push(
      { label: '_$ORIDATA', kind: monaco.languages.CompletionItemKind.Variable, documentation: 'Original data reference', insertText: '_$ORIDATA', range: range, sortText: '00_ORIDATA' }
    );
    
    // 为field引用添加建议
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      suggestions.push({
        label: '_$field_reference',
        kind: monaco.languages.CompletionItemKind.Snippet,
        documentation: 'Reference to another field value',
        insertText: '_$' + dynamicFieldKeys.value[0],
        range: range,
        sortText: '01_field_ref'
      });
    }

    // Sequence context reference (only meaningful inside <event>)
    if (context.parentTags.includes('event')) {
      suggestions.push({
        label: '_@context_key',
        kind: monaco.languages.CompletionItemKind.Reference,
        documentation: 'Read from sequence context — use to match a value saved by a previous event\'s <append field="_@key">. E.g. _@file.current',
        insertText: '_@',
        range: range,
        sortText: '02_seq_ctx_ref'
      });
    }
  }

  // append标签内容建议 - 在event内部时提供sequence context相关提示
  if (context.currentTag === 'append') {
    // _$ field reference (always useful)
    suggestions.push(
      { label: '_$ORIDATA', kind: monaco.languages.CompletionItemKind.Variable, documentation: 'Original data reference', insertText: '_$ORIDATA', range: range, sortText: '00_ORIDATA' }
    );
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach((field, index) => {
        if (!suggestions.some(s => s.label === '_$' + field)) {
          suggestions.push({
            label: '_$' + field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Reference current event field: ${field}`,
            insertText: '_$' + field,
            range: range,
            sortText: `01_${String(index).padStart(3, '0')}_${field}`
          });
        }
      });
    }
  }
  
  // del标签内容补全 - 字段列表
  if (context.currentTag === 'del') {
    // Add individual fields from sample data
    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Delete field: ${field}`,
            insertText: field,
            range: range,
            sortText: `0_${field}` // Higher priority than common fields
          });
        }
      });
      
      // Add common field combinations for deletion
      const topFields = dynamicFieldKeys.value.slice(0, 4);
      if (topFields.length >= 2) {
        suggestions.push({
          label: topFields.slice(0, 2).join(','),
          kind: monaco.languages.CompletionItemKind.Snippet,
          documentation: 'Delete multiple fields from sample data',
          insertText: topFields.slice(0, 2).join(','),
          range: range,
          sortText: '0_delete_combo_2'
        });
      }
      if (topFields.length >= 3) {
        suggestions.push({
          label: topFields.slice(0, 3).join(','),
          kind: monaco.languages.CompletionItemKind.Snippet,
          documentation: 'Delete multiple fields from sample data',
          insertText: topFields.slice(0, 3).join(','),
          range: range,
          sortText: '0_delete_combo_3'
        });
      }
    }
    
  }
  
  // ---------------------------------------------------------------------
  //  字段占位符补全 ($field[<cursor>])
  // ---------------------------------------------------------------------
  // 适用于 filter / node / append / plugin 等标签的文本内容区域，
  // 当光标位于 "$field[" 之后且尚未输入右括号时，提供字段名补全。
  // ---------------------------------------------------------------------
  const fieldPlaceholderMatch = context.beforeCursor.match(/\$field\[[^\]]*$/);
  if (fieldPlaceholderMatch) {
    // 计算替换范围：从左方括号后的首字符开始至光标位置
    const startColumn = context.beforeCursor.lastIndexOf('[') + 2; // +2 因为 monaco column 从 1 开始
    const customRange = range; // 使用默认 range 以避免未定义的 position 引用

    if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
      dynamicFieldKeys.value.forEach(field => {
        if (!suggestions.some(s => s.label === field)) {
          suggestions.push({
            label: field,
            kind: monaco.languages.CompletionItemKind.Field,
            documentation: `Sample data field: ${field}`,
            insertText: field,
            range: customRange,
            sortText: `0_${field}`
          });
        }
      });
    }

  }
  
  return { suggestions };
}

// Check if user is inside function parameters
function checkIfInFunctionParameters(context) {
  const { beforeCursor } = context;
  
  // Look for pattern like: functionName(cursor_position)
  // Find the last opening parenthesis
  const lastOpenParen = beforeCursor.lastIndexOf('(');
  const lastCloseParen = beforeCursor.lastIndexOf(')');
  
  // If there's an opening parenthesis after the last closing parenthesis, we're likely inside parameters
  if (lastOpenParen > lastCloseParen && lastOpenParen !== -1) {
    // Check if there's a function name before the opening parenthesis
    const beforeParen = beforeCursor.substring(0, lastOpenParen);
    const functionMatch = beforeParen.match(/([a-zA-Z_][a-zA-Z0-9_]*)\s*$/);
    
    if (functionMatch) {
      // Additional validation: make sure there's actual content after the opening parenthesis
      // or the cursor is right after a comma (indicating a parameter position)
      const afterParen = beforeCursor.substring(lastOpenParen + 1);
      const isValidParamPosition = 
        afterParen.length > 0 || // Content after opening paren
        beforeCursor.endsWith('(') || // Right after opening paren
        beforeCursor.match(/,\s*$/) || // After a comma
        beforeCursor.match(/\(\s*$/) // After opening paren with spaces
      
      if (isValidParamPosition) {
        return {
          isInParams: true,
          functionName: functionMatch[1],
          parameterText: afterParen
        };
      }
    }
  }
  
  return { isInParams: false };
}

// Add field suggestions for function parameters
function addFieldSuggestionsForFunctionParams(suggestions, range, context) {
  // Add dynamic fields from sample data
  if (dynamicFieldKeys.value && dynamicFieldKeys.value.length > 0) {
    dynamicFieldKeys.value.forEach(field => {
      if (!suggestions.some(s => s.label === field)) {
        suggestions.push({
          label: field,
          kind: monaco.languages.CompletionItemKind.Field,
          documentation: `Field from sample data: ${field}`,
          insertText: field,
          range: range,
          sortText: `0_${field}` // Higher priority than common fields
        });
      }
    });
  }
  
  // Add special data references (highest priority)
  const specialRefs = [
    { label: '_$ORIDATA', desc: 'Original data reference', insertText: '_$ORIDATA' }
  ];
  
  specialRefs.forEach(ref => {
    if (!suggestions.some(s => s.label === ref.label)) {
      suggestions.push({
        label: ref.label,
        kind: monaco.languages.CompletionItemKind.Variable,
        documentation: ref.desc,
        insertText: ref.insertText,
        range: range,
        sortText: `00_${ref.label}` // Highest priority
      });
    }
  });
  
  // Add common parameter patterns
  const patterns = [
    { label: 'true', desc: 'Boolean true value', insertText: 'true' },
    { label: 'false', desc: 'Boolean false value', insertText: 'false' }
  ];
  
  patterns.forEach(pattern => {
    if (!suggestions.some(s => s.label === pattern.label)) {
      suggestions.push({
        label: pattern.label,
        kind: monaco.languages.CompletionItemKind.Value,
        documentation: pattern.desc,
        insertText: pattern.insertText,
        range: range,
        sortText: `3_${pattern.label}` // Lowest priority
      });
    }
  });
}

// 辅助函数
function getIndentLevel(line) {
  const match = line.match(/^(\s*)/);
  return match ? match[1].length : 0;
}


// 暴露方法给父组件
defineExpose({
  focus: () => {
    try {
      if (isEditorValid(editor)) {
        editor.focus();
      }
    } catch (error) {
      console.warn('Failed to focus editor:', error);
    }
  },
  getValue: () => {
    try {
      return isEditorValid(editor) ? editor.getValue() : '';
    } catch (error) {
      console.warn('Failed to get editor value:', error);
      return '';
    }
  },
  setValue: (value) => {
    try {
      if (isEditorValid(editor)) {
        editor.setValue(value || '');
      }
    } catch (error) {
      console.warn('Failed to set editor value:', error);
    }
  },
  getEditor: () => editor,
  getDiffEditor: () => diffEditor
});

// 全局插件补全建议缓存 - 跨组件实例共享
const globalPluginSuggestionsCache = new Map();
let lastPluginDataHash = '';

// 计算插件数据hash用于缓存失效检测
const calculatePluginDataHash = () => {
  try {
    const plugins = pluginComponents.value || []; // Include all plugins for hash calculation
    const pluginIds = plugins.map(p => p.id).sort().join(',');
    const parameterKeys = Object.keys(pluginParametersCache.value || {}).sort().join(',');
    return `${pluginIds}:${parameterKeys}`;
  } catch (error) {
    console.warn('Error calculating plugin data hash:', error);
    return Date.now().toString(); // fallback to timestamp
  }
};

// 智能获取插件补全建议（带缓存）
const getPluginSuggestions = (range, isInCheckNode = false) => {
  const cacheKey = `${isInCheckNode ? 'check' : 'all'}_plugins`;
  const currentHash = calculatePluginDataHash();
  
  // 检查数据是否有变化
  if (currentHash !== lastPluginDataHash) {
    // 插件数据有变化，清理所有缓存
    globalPluginSuggestionsCache.clear();
    lastPluginDataHash = currentHash;
  }
  
  // 检查缓存
  if (globalPluginSuggestionsCache.has(cacheKey)) {
    const cached = globalPluginSuggestionsCache.get(cacheKey);
    // 更新range（因为每次调用时的range可能不同）
    return cached.map(suggestion => ({
      ...suggestion,
      range: range
    }));
  }
  
  // 构建新的补全建议
  const suggestions = [];
  const validPlugins = (pluginComponents.value || []); // Include all plugins, including those with temporary versions
  
  validPlugins.forEach(plugin => {
    // For checknode, only show plugins with bool return type
    if (isInCheckNode && plugin.returnType !== 'bool') {
      return; // Skip this plugin
    }
    
    const cachedParameters = (pluginParametersCache.value || {})[plugin.id];
    const hasParameterInfo = plugin.id in (pluginParametersCache.value || {});
    
    let insertText = plugin.id;
    let documentation = `Plugin: ${plugin.id}`;
    
    if (hasParameterInfo && cachedParameters && cachedParameters.length > 0) {
      // Create parameter template based on actual plugin signature
      const paramSnippets = cachedParameters.map((param) => {
        switch (param.type) {
          case 'string':
            return param.name;
          case 'int':
          case 'float':
            return param.name;
          case 'bool':
            return 'true';
          case '...interface{}':
            return '_$ORIDATA';
          default:
            return param.type.includes('interface') ? '_$ORIDATA' : param.name;
        }
      }).join(', ');
      
      insertText = `${plugin.id}(${paramSnippets})`;
      
      const paramDocs = cachedParameters.map(p => 
        `${p.name}: ${p.type}${p.required ? ' (required)' : ' (optional)'}`
      ).join('\n');
      documentation = `Plugin: ${plugin.id}\n\nParameters:\n${paramDocs}`;
    } else if (hasParameterInfo) {
      insertText = `${plugin.id}()`;
      documentation = `Plugin: ${plugin.id}\n\nNo parameters required`;
    } else {
      insertText = `${plugin.id}()`;
      documentation = `Plugin: ${plugin.id}\n\nLoading parameter information...`;
      
      // 异步获取参数，但不阻塞当前补全
      getPluginParameters(plugin.id).then(() => {
        // 参数获取完成后，清理缓存以便下次使用最新数据
        globalPluginSuggestionsCache.delete(cacheKey);
      }).catch(error => {
        console.debug(`Could not fetch parameters for plugin ${plugin.id}:`, error);
      });
    }
    
    // Create user-friendly label
    let pluginLabel;
    if (hasParameterInfo && cachedParameters && cachedParameters.length > 0) {
      const simpleParams = cachedParameters.map(param => param.name).join(', ');
      pluginLabel = `${plugin.id}(${simpleParams})`;
    } else {
      pluginLabel = `${plugin.id}()`;
    }
    
    suggestions.push({
      label: pluginLabel,
      kind: monaco.languages.CompletionItemKind.Function,
      documentation: documentation,
      insertText: insertText,
      range: range, // 这个会在返回时动态更新
      sortText: `0_${plugin.id}` // Higher priority for actual plugins
    });
  });
  
  // 缓存结果（不包含range，因为range每次都不同）
  const cacheableSuggestions = suggestions.map(s => ({ ...s, range: null }));
  globalPluginSuggestionsCache.set(cacheKey, cacheableSuggestions);
  
  return suggestions;
};

</script>

<style>
/* Import programming fonts - local version to avoid network timeout */
@import url('../assets/fonts/jetbrains-mono.css');

.monaco-editor-wrapper {
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  border: none;
  overflow: hidden;
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace;
  -webkit-font-smoothing: antialiased;
  -moz-osx-font-smoothing: grayscale;
  font-feature-settings: "liga" 1, "calt" 1;
}





.monaco-editor-container {
  width: 100%;
  height: 100%;
  flex: 1;
  min-height: 300px;
  margin: 0;
  padding: 0;
  border: none;
  border-radius: 0;
  overflow: hidden;
}

/* 确保diff编辑器完全填满整个容器 */
.monaco-diff-editor {
  width: 100% !important;
  height: 100% !important;
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
}

.monaco-diff-editor .editor.original,
.monaco-diff-editor .editor.modified {
  width: 50% !important;
  margin: 0 !important;
  padding: 0 !important;
}

/* 移除所有边距和空白 */
.monaco-diff-editor .decorationsOverviewRuler {
  display: none !important;
}

.monaco-diff-editor .diffOverview {
  width: 0 !important;
  display: none !important;
}

/* 移除编辑器内部的边距 */
.monaco-editor .overflow-guard,
.monaco-diff-editor .overflow-guard {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
}

/* 确保编辑器内容区域填满 */
.monaco-editor .monaco-scrollable-element,
.monaco-diff-editor .monaco-scrollable-element {
  margin: 0 !important;
  padding: 0 !important;
}

/* 移除编辑器周围的空白 */
.monaco-editor,
.monaco-diff-editor {
  border-radius: 0 !important;
  box-shadow: none !important;
}

/* 确保编辑器视口填满 */
.monaco-editor .view-overlays,
.monaco-diff-editor .view-overlays,
.monaco-editor .view-lines,
.monaco-diff-editor .view-lines {
  margin: 0 !important;
  padding: 0 !important;
}

/* 强制移除所有可能的边距和填充 */
.monaco-editor *,
.monaco-diff-editor * {
  box-sizing: border-box !important;
}

.monaco-editor .monaco-editor-background,
.monaco-diff-editor .monaco-editor-background {
  margin: 0 !important;
  padding: 0 !important;
}

/* 确保编辑器完全贴合容器边缘 */
.monaco-editor .lines-content,
.monaco-diff-editor .lines-content {
  margin: 0 !important;
  padding: 0 !important;
}

.monaco-editor .view-zone,
.monaco-diff-editor .view-zone {
  margin: 0 !important;
  padding: 0 !important;
}

/* Ensure consistent display between read-only and edit modes */
.monaco-editor,
.monaco-diff-editor {
  margin: 0 !important;
  padding: 0 !important;
}

/* Force consistent top spacing for all editor modes */
.monaco-editor .monaco-editor-background,
.monaco-diff-editor .monaco-editor-background {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor content */
.monaco-editor .view-lines,
.monaco-diff-editor .view-lines {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor viewport */
.monaco-editor .view-overlays,
.monaco-diff-editor .view-overlays {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor scrollable element */
.monaco-editor .monaco-scrollable-element,
.monaco-diff-editor .monaco-scrollable-element {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor overflow guard */
.monaco-editor .overflow-guard,
.monaco-diff-editor .overflow-guard {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor lines content */
.monaco-editor .lines-content,
.monaco-diff-editor .lines-content {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor view zone */
.monaco-editor .view-zone,
.monaco-diff-editor .view-zone {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor margin view overlays */
.monaco-editor .margin-view-overlays,
.monaco-diff-editor .margin-view-overlays {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor glyph margin */
.monaco-editor .glyph-margin,
.monaco-diff-editor .glyph-margin {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* Force consistent top spacing for editor line numbers */
.monaco-editor .line-numbers,
.monaco-diff-editor .line-numbers {
  margin-top: 0 !important;
  padding-top: 0 !important;
}

/* 最强制性的样式 - 确保完全填满 */
.monaco-editor-wrapper,
.monaco-editor-container,
.monaco-editor,
.monaco-diff-editor {
  position: relative !important;
  top: 0 !important;
  left: 0 !important;
  right: 0 !important;
  bottom: 0 !important;
}

/* 移除任何可能的默认间距 */
.monaco-editor .monaco-editor,
.monaco-diff-editor .monaco-editor {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  outline: none !important;
}

/* 确保编辑器区域完全贴合 */
.monaco-editor .editor-container,
.monaco-diff-editor .editor-container {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
}

/* 项目组件关键字样式 - INPUT/OUTPUT/RULESET */
.monaco-editor .token.project\.input,
.monaco-diff-editor .token.project\.input {
  color: #28a745 !important;
  font-weight: bold !important;
}

.monaco-editor .token.project\.output,
.monaco-diff-editor .token.project\.output {
  color: #e36209 !important;
  font-weight: bold !important;
}

.monaco-editor .token.project\.ruleset,
.monaco-diff-editor .token.project\.ruleset {
  color: #6f42c1 !important;
  font-weight: bold !important;
}

.monaco-editor .token.project\.agent,
.monaco-diff-editor .token.project\.agent {
  color: #bf8700 !important;
  font-weight: bold !important;
}

/* 错误行样式 - 柔和现代风格 */
.monaco-error-line {
  background-color: rgba(209, 36, 47, 0.08) !important;  /* 极淡的现代红色背景 */
  border-left: 2px solid rgba(209, 36, 47, 0.4) !important;  /* 更细更淡的边框 */
  box-shadow: inset 0 0 0 1px rgba(209, 36, 47, 0.05) !important;  /* 细微边框效果 */
}

.monaco-error-line-decoration {
  background-color: rgba(209, 36, 47, 0.6) !important;  /* 柔和的装饰颜色 */
  width: 3px !important;
  margin-left: 3px !important;
  border-radius: 1px !important;
}

/* Diff编辑器样式优化 */
.monaco-diff-editor .editor-container {
  height: 100%;
}

.monaco-diff-editor .diffOverview {
  border-left: 1px solid #ddd;
}

/* 增强差异显示 */
.monaco-editor .line-insert,
.monaco-diff-editor .line-insert,
.monaco-editor-background .insertedLineBackground {
  background-color: rgba(155, 240, 155, 0.2) !important;
}

.monaco-editor .line-delete,
.monaco-diff-editor .line-delete,
.monaco-editor-background .removedLineBackground {
  background-color: rgba(255, 160, 160, 0.2) !important;
}

.monaco-editor .char-insert,
.monaco-diff-editor .char-insert,
.monaco-editor .inserted-text,
.monaco-diff-editor .inserted-text {
  background-color: rgba(155, 240, 155, 0.5) !important;
  border: none !important;
}

.monaco-editor .char-delete,
.monaco-diff-editor .char-delete,
.monaco-editor .removed-text,
.monaco-diff-editor .removed-text {
  background-color: rgba(255, 160, 160, 0.5) !important;
  border: none !important;
  text-decoration: line-through;
}

/* 修复差异编辑器分隔线 */
.monaco-diff-editor .diffViewport {
  background-color: rgba(0, 0, 255, 0.4);
}

/* 确保滚动条正确显示 */
.monaco-scrollable-element {
  visibility: visible !important;
}

/* 修复差异编辑器高度问题 */
.monaco-editor, 
.monaco-diff-editor, 
.monaco-editor .overflow-guard, 
.monaco-diff-editor .overflow-guard {
  height: 100% !important;
}

/* 确保编辑器内容可见 */
.monaco-editor .monaco-scrollable-element,
.monaco-diff-editor .monaco-scrollable-element {
  width: 100% !important;
  height: 100% !important;
}

/* 字体优化 */
.monaco-editor .view-lines,
.monaco-diff-editor .view-lines {
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace !important;
  font-size: 14px !important;
  line-height: 21px !important;
  font-weight: 400 !important;
  -webkit-font-smoothing: antialiased !important;
  -moz-osx-font-smoothing: grayscale !important;
  font-feature-settings: "liga" 1, "calt" 1 !important;
}

/* 行号字体优化 */
.monaco-editor .margin-view-overlays .line-numbers,
.monaco-diff-editor .margin-view-overlays .line-numbers {
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace !important;
  font-size: 13px !important;
  font-weight: 400 !important;
  -webkit-font-smoothing: antialiased !important;
  -moz-osx-font-smoothing: grayscale !important;
}

/* minimap字体优化 */
.monaco-editor .minimap,
.monaco-diff-editor .minimap {
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace !important;
  -webkit-font-smoothing: antialiased !important;
  -moz-osx-font-smoothing: grayscale !important;
}

/* 自动完成建议框字体优化 */
.monaco-editor .suggest-widget,
.monaco-diff-editor .suggest-widget {
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace !important;
  font-size: 13px !important;
  -webkit-font-smoothing: antialiased !important;
  -moz-osx-font-smoothing: grayscale !important;
}

/* 悬停提示字体优化 */
.monaco-editor .monaco-hover,
.monaco-diff-editor .monaco-hover {
  font-family: "JetBrains Mono", "Fira Code", "Cascadia Code", "SF Mono", Monaco, Menlo, "Ubuntu Mono", Consolas, "Liberation Mono", "DejaVu Sans Mono", "Courier New", monospace !important;
  font-size: 13px !important;
  -webkit-font-smoothing: antialiased !important;
  -moz-osx-font-smoothing: grayscale !important;
}


</style> 
