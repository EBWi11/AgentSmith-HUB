import * as monaco from 'monaco-editor/esm/vs/editor/editor.api';
import 'monaco-editor/esm/vs/language/json/monaco.contribution';
import { configureEditorLanguages } from './editor/languageConfig';
import 'monaco-editor/esm/vs/editor/contrib/suggest/browser/suggestController.js';
import 'monaco-editor/esm/vs/editor/contrib/snippet/browser/snippetController2.js';
import 'monaco-editor/esm/vs/editor/contrib/find/browser/findController.js';
import 'monaco-editor/esm/vs/editor/contrib/comment/browser/comment.js';
import 'monaco-editor/esm/vs/editor/contrib/contextmenu/browser/contextmenu.js';
import 'monaco-editor/esm/vs/editor/contrib/parameterHints/browser/parameterHints.js';
import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker';
import jsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker';

// 注册Monaco编辑器的workers
self.MonacoEnvironment = {
  getWorker(_, label) {
    if (label === 'json') {
      return new jsonWorker();
    }
    return new editorWorker();
  }
};

// HUB supplies its own YAML and Ruleset XML tokenizers and completions.
monaco.languages.register({ id: 'yaml', extensions: ['.yaml', '.yml'] });
monaco.languages.register({ id: 'xml', extensions: ['.xml'] });
monaco.languages.register({ id: 'go', extensions: ['.go'] });
monaco.languages.setMonarchTokensProvider('go', {
  tokenizer: {
    root: [
      [/\/\/.*$/, 'comment'],
      [/\/\*/, 'comment', '@comment'],
      [/`/, 'string', '@rawString'],
      [/[{}()[\]]/, '@brackets'],
      [/"(?:\\.|[^"\\])*"/, 'string'],
      [/'(?:\\.|[^'\\])*'/, 'string'],
      [/\b(?:func|package|import|const|var|type|struct|interface|map|chan|go|defer|if|else|switch|case|for|range|return|break|continue|fallthrough|select|default)\b/, 'keyword'],
      [/\b(?:true|false|nil|iota)\b/, 'keyword'],
      [/\b(?:int|int8|int16|int32|int64|uint|uint8|uint16|uint32|uint64|float32|float64|complex64|complex128|byte|rune|string|bool|error)\b/, 'type'],
      [/\d+/, 'number'],
      [/[A-Z][a-zA-Z0-9_]*/, 'type.identifier'],
      [/[a-z][a-zA-Z0-9_]*/, 'identifier'],
    ],
    rawString: [
      [/[^`]+/, 'string'],
      [/`/, 'string', '@pop'],
    ],
    comment: [
      [/[^/*]+/, 'comment'],
      [/\/\*/, 'comment', '@push'],
      [/\*\//, 'comment', '@pop'],
      [/[/*]/, 'comment']
    ]
  }
});

configureEditorLanguages(monaco.languages);

export default monaco;
