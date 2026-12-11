import monaco from '../monaco-loader.js';
import { componentYamlSuggestions } from './componentYaml.js';
import { rulesetSuggestions, rulesetSignatureHelp } from './rulesetCompletions.js';
import { goPluginSuggestions } from './goCompletions.js';

function normalizeComponentType(type) {
  return (type || '').toString().trim().toLowerCase();
}

export function isRulesetComponent(type) {
  const normalized = normalizeComponentType(type);
  return normalized === 'ruleset' || normalized === 'rulesets';
}

export function setModelComponent(model, type, id) {
  if (model && typeof model === 'object') {
    model.__agentsmithComponentType = normalizeComponentType(type);
    model.__agentsmithComponentId = id;
  }
}

function getModelComponentType(model) {
  const modelType = model && typeof model === 'object' ? model.__agentsmithComponentType : '';
  const normalized = normalizeComponentType(modelType);
  return normalized || 'unknown';
}

// Global registration flag to prevent conflicts
let providersRegistered = false;

// Register language providers
export function registerLanguageProviders(dataCache) {
  // Prevent duplicate registration to avoid Monaco internal conflicts
  if (providersRegistered) {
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
        [/[a-zA-Z_][\w:.-]*/, { token: 'xml.tag', switchTo: '@tagContent' }],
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



  const catalog = type => {
    if (['agents', 'skills'].includes(type) && !dataCache.llmAvailable) return null;
    return dataCache.getComponentData(type) || [];
  };

  monaco.languages.registerCompletionItemProvider('yaml', {
    triggerCharacters: [':', ' ', '-', '>', '.', '[', ','],
    provideCompletionItems(model, position) {
      return { suggestions: componentYamlSuggestions(model, position, getModelComponentType(model), catalog, monaco.languages) };
    },
  });

  monaco.languages.registerCompletionItemProvider('xml', {
    triggerCharacters: ['<', '/', ' ', '=', '"', "'", ',', '(', '.', '$', '@'],
    provideCompletionItems(model, position) {
      const type = getModelComponentType(model);
      if (!isRulesetComponent(type) && type !== 'unknown') return { suggestions: [] };
      const fields = dataCache.rulesetFields.get(model.__agentsmithComponentId)?.data.fieldKeys ?? [];
      return { suggestions: rulesetSuggestions(model, position, fields, catalog('plugins'), monaco.languages) };
    },
  });

  monaco.languages.registerSignatureHelpProvider('xml', {
    signatureHelpTriggerCharacters: ['(', ','],
    signatureHelpRetriggerCharacters: [',', ')'],
    provideSignatureHelp(model, position) {
      return isRulesetComponent(getModelComponentType(model))
        ? rulesetSignatureHelp(model, position, catalog('plugins')) : null;
    },
  });

  monaco.languages.registerCompletionItemProvider('go', {
    triggerCharacters: ['.', '"', '(', ' '],
    provideCompletionItems(model, position) {
      return /^plugins?$/.test(getModelComponentType(model))
        ? goPluginSuggestions(model, position, monaco.languages) : { suggestions: [] };
    },
  });

  // Mark providers as registered globally
  providersRegistered = true;
}
