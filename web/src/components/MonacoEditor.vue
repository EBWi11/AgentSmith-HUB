<template>
  <!-- Exclude Monaco (including native EditContext) from Vue Flow's global shortcuts. -->
  <div class="monaco-editor-wrapper nokey">
    <div ref="container" class="monaco-editor-container"></div>
  </div>
</template>

<script setup>
import { ref, watch, onMounted, onBeforeUnmount } from 'vue';
import monaco from '@/monaco-loader.js';
import { useDataCacheStore } from '@/stores/dataCache';
import { registerEditorActions } from '@/editor/editorActions.js';
import { isRulesetComponent, registerLanguageProviders, setModelComponent } from '@/editor/providers.js';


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

// Watch for dynamic field changes to trigger suggestions
watch(
  () => dataCache.rulesetFields.get(props.componentId)?.data.fieldKeys,
  (fieldKeys) => {
    if (fieldKeys?.length && !props.readOnly && isRulesetComponent(props.componentType) &&
        isEditorValid(editor) && editor.hasTextFocus()) {
      editor.trigger('dynamic-fields', 'editor.action.triggerSuggest', {});
    }
  }
);

async function preloadCompletionCatalog() {
  try {
    await dataCache.fetchFeatures();
  } catch {
    // A failed feature lookup does not block base component suggestions.
  }
  const types = ['inputs', 'outputs', 'rulesets', 'plugins'];
  if (dataCache.llmAvailable) types.push('agents', 'skills');
  await Promise.allSettled(types.map(type => dataCache.fetchComponents(type)));
}

onMounted(() => {
  setupMonacoTheme();
  registerLanguageProviders(dataCache);
  initializeEditor();
  void preloadCompletionCatalog();
  
  // Add window resize listener to ensure correct editor layout
  window.addEventListener('resize', handleResize);
  
  // Initial layout adjustment
  setTimeout(() => {
    handleResize();
  }, 200);
});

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
    quickSuggestions: props.readOnly ? false : { other: 'on', strings: 'on', comments: 'off' },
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
    setModelComponent(originalModel, props.componentType, props.componentId);
    setModelComponent(modifiedModel, props.componentType, props.componentId);
    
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
    setModelComponent(editor.getModel(), props.componentType, props.componentId);
    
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
  
  registerEditorActions(editor);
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
watch(() => props.language, () => {
  if (editor && editor.getModel()) {
    try {
      const model = editor.getModel();
      if (model) {
        monaco.editor.setModelLanguage(model, getLanguage());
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
      editor.updateOptions({
        readOnly: newReadOnly,
        quickSuggestions: newReadOnly ? false : { other: 'on', strings: 'on', comments: 'off' },
        suggestOnTriggerCharacters: !newReadOnly,
        acceptSuggestionOnEnter: newReadOnly ? 'off' : 'on',
        tabCompletion: newReadOnly ? 'off' : 'on',
      });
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
watch(() => [props.componentType, props.componentId], ([newType, newId]) => {
  if (isRulesetComponent(newType) && newId) {
    dataCache.fetchRulesetFields(newId);
  }

  // Keep completion context bound to each Monaco model.
  if (isEditorValid(editor)) {
    setModelComponent(editor.getModel(), newType, newId);
  }
  if (isEditorValid(diffEditor)) {
    setModelComponent(diffEditor.getOriginalEditor().getModel(), newType, newId);
    setModelComponent(diffEditor.getModifiedEditor().getModel(), newType, newId);
  }
}, { immediate: true });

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
