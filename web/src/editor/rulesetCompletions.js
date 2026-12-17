import { editorRange } from './completionRange.js'

const checkTypes = [
  'EQU', 'NEQ', 'INCL', 'NI', 'START', 'END', 'NSTART', 'NEND',
  'NCS_EQU', 'NCS_NEQ', 'NCS_INCL', 'NCS_NI', 'NCS_START', 'NCS_END', 'NCS_NSTART', 'NCS_NEND',
  'MT', 'LT', 'REGEX', 'ISNULL', 'NOTNULL', 'PLUGIN',
]
const checkTypeDescriptions = {
  EQU: 'Equals', NEQ: 'Does not equal', INCL: 'Contains', NI: 'Does not contain',
  START: 'Starts with', END: 'Ends with', NSTART: 'Does not start with', NEND: 'Does not end with',
  MT: 'Greater than', LT: 'Less than', REGEX: 'Regular expression match',
  ISNULL: 'Field is missing or empty', NOTNULL: 'Field exists and is non-empty',
  PLUGIN: 'Use a plugin that returns a boolean',
}
const attributeDescriptions = {
  count_field: 'Field to sum or count distinct values from.',
  count_type: 'Omit this attribute to count events. SUM totals a field and CLASSIFY counts distinct values.',
  event_time: 'Field containing the event timestamp.',
  group_by: 'Comma-separated field paths used to group events.',
  local_cache: 'Keep this rule operator’s state on the local node.',
  pattern: 'Regular expression matching the portions of the field to mask.',
}
const booleans = ['true', 'false']
const checks = ['check', 'threshold']
const rulesetTags = {
  root: { attributes: ['type', 'name', 'author'], values: { type: ['DETECTION', 'EXCLUDE'] }, children: ['rule'], template: ' type="${1:DETECTION}"' },
  rule: { attributes: ['id', 'name'], children: ['checklist', ...checks, 'iterator', 'append', 'modify', 'mask', 'plugin', 'del', 'sequence'], template: ' id="${1:rule_id}" name="${2:Rule name}"' },
  checklist: { attributes: ['condition'], children: checks },
  check: { attributes: ['type', 'field', 'id', 'logic', 'delimiter'], values: { type: checkTypes, logic: ['AND', 'OR'] }, template: ' type="${1:EQU}" field="${2:field}"' },
  threshold: { attributes: ['id', 'group_by', 'range', 'count_type', 'count_field', 'local_cache', 'value'], values: { count_type: ['SUM', 'CLASSIFY'], local_cache: booleans }, template: ' group_by="${1:field}" range="${2:1m}"', body: '${3:3}' },
  iterator: { attributes: ['type', 'field', 'variable'], values: { type: ['ANY', 'ALL'] }, children: [...checks, 'checklist'], template: ' type="${1:ANY}" field="${2:array}" variable="${3:item}"' },
  append: { attributes: ['field', 'type'], values: { type: ['PLUGIN'] }, template: ' field="${1:field}"' },
  modify: { attributes: ['field', 'type'], values: { type: ['PLUGIN'] }, template: ' field="${1:field}"' },
  mask: { attributes: ['field', 'pattern'], template: ' field="${1:field}"' },
  plugin: { attributes: [] },
  del: { attributes: [] },
  sequence: { attributes: ['within', 'group_by', 'local_cache'], values: { local_cache: booleans }, children: ['event', 'condition'], template: ' within="${1:5m}" group_by="${2:field}"' },
  event: { attributes: ['id', 'event_time', 'group_by'], children: ['check', 'checklist', 'threshold', 'append'], template: ' id="${1:event_id}"' },
  condition: { attributes: [] },
}

const fieldAttributes = new Set(['field', 'count_field', 'event_time', 'group_by'])
const xmlEntities = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&apos;' }
const escapeXml = value => value.replace(/[&<>"']/g, char => xmlEntities[char])
const snippetEscape = value => value.replace(/[\\$}]/g, '\\$&')
const fieldToken = /[\w.$@#\\-]+$/
const fieldTokenSuffix = /^[\w.$@#\\-]+/
const attributes = text => Object.fromEntries(Array.from(text.matchAll(/([\w:.-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g),
  ([, key, double, single]) => [key, double ?? single]))

// Lex one XML token at a time, including incomplete tokens at the cursor.
function nextToken(text, offset) {
  const start = text.indexOf('<', offset)
  if (start === -1) return null
  for (const [opening, closing] of [['<!--', '-->'], ['<![CDATA[', ']]>'], ['<?', '?>'], ['<!', '>']]) {
    if (!text.startsWith(opening, start)) continue
    const end = text.indexOf(closing, start + opening.length)
    return { end: end < 0 ? null : end + closing.length, ignored: true }
  }
  const raw = text.slice(start + 1)
  const closing = raw.startsWith('/')
  const name = raw.match(/^\/?([A-Za-z_][\w:.-]*)/)?.[1] || ''
  let quote = ''
  let quoteStart = -1
  for (let i = start + 1; i < text.length; i++) {
    const char = text[i]
    if (char === quote) quote = ''
    else if (!quote && (char === '"' || char === "'")) {
      quote = char
      quoteStart = i
    }
    else if (!quote && char === '<') return { end: i, ignored: true }
    else if (!quote && char === '>') {
      return {
        start, end: i + 1, closing, name, selfClosing: text[i - 1] === '/',
        attrs: attributes(text.slice(start + 1 + Number(closing) + name.length, i)),
      }
    }
  }
  return { start, end: null, closing, name, quote, quoteStart, raw }
}

export function rulesetContext(text) {
  const stack = []
  let offset = 0
  for (let token; (token = nextToken(text, offset)); offset = token.end) {
    if (token.end == null) return { stack, token }
    if (token.ignored || !token.name) continue
    if (token.closing) {
      const index = stack.findLastIndex(tag => tag.name === token.name)
      if (index !== -1) stack.length = index
    } else if (!token.selfClosing) {
      stack.push(token)
    }
  }
  return { stack }
}

function positionContext(model, position) {
  const offset = model.getOffsetAt(position)
  const line = model.getLineContent(position.lineNumber)
  const text = model.getValue()
  const before = line.slice(0, position.column - 1)
  const after = line.slice(position.column - 1)
  const { stack, token } = rulesetContext(text.slice(0, offset))
  return { offset, text, before, after, stack, token, parent: stack.at(-1) }
}

function tokenRange(position, prefix, suffix) {
  const offset = position.column - 1
  return editorRange(position, offset - prefix.length, offset + suffix.length)
}

function addFields(keys, range, kinds, prefix = '') {
  return keys.map((key, index) => ({
    label: prefix + key, kind: kinds.Field, insertText: prefix + escapeXml(key), range,
    documentation: 'Sample data field: ' + key,
    sortText: String(index).padStart(5, '0'),
  }))
}

function fieldsInScope(fieldKeys, stack) {
  const iterator = stack.findLast(tag => tag.name === 'iterator')
  if (!iterator?.attrs.variable || !iterator.attrs.field) return fieldKeys
  const { field, variable } = iterator.attrs
  const indexed = field + '.#_'
  const children = fieldKeys.filter(key => key.startsWith(indexed))
    .map(key => variable + key.slice(indexed.length).replace(/^\d+/, ''))
  return [...new Set([variable, ...children])]
}

function conditionIds(text, parent, names, includeIterators) {
  let depth = 0
  let offset = parent.end
  const ids = []
  let thresholds = 0
  let iteratorChildren
  for (let tag; (tag = nextToken(text, offset)) && tag.end != null; offset = tag.end) {
    if (tag.ignored) continue
    if (tag.closing) {
      if (depth === 0) break
      depth--
      if (depth === 0 && iteratorChildren) {
        const [child] = iteratorChildren
        if (iteratorChildren.length === 1 && child.name === 'check' && child.attrs.id) ids.push(child.attrs.id)
        iteratorChildren = undefined
      }
    } else {
      if (includeIterators && depth === 0 && tag.name === 'iterator' && !tag.selfClosing) iteratorChildren = []
      if (depth === 1 && iteratorChildren) iteratorChildren.push(tag)
      if (depth === 0 && names.includes(tag.name)) {
        if (tag.name === 'threshold' && parent.name !== 'rule') {
          ids.push(tag.attrs.id || 'threshold_' + thresholds)
          thresholds++
        } else if (tag.attrs.id) ids.push(tag.attrs.id)
      }
      if (!tag.selfClosing) depth++
    }
  }
  // An ambiguous ID cannot be selected as an operand in this scope.
  const seen = new Set()
  const repeated = new Set()
  for (const id of ids) {
    if (seen.has(id)) repeated.add(id)
    seen.add(id)
  }
  return [...seen].filter(id => !repeated.has(id))
}

function conditionItems(context, range, kinds, parent, names, operators) {
  const owner = context.stack.at(-1)
  const ruleChecklist = parent.name === 'checklist' && owner?.name === 'rule'
  const ids = conditionIds(context.text, parent, names, ruleChecklist)
  if (ruleChecklist) {
    // A condition may also name a rule-level element by ID: any check, threshold
    // or single-check iterator the rule declares as a direct child.
    for (const id of conditionIds(context.text, owner, ['check', 'threshold'], true)) {
      if (!ids.includes(id)) ids.push(id)
    }
  }
  const prefix = context.before.replace(/[\w-]*$/, '')
  const previous = prefix.trimEnd().match(/[\w-]+$/)?.[0].toLowerCase()
  const expectsOperator = /[\w)]\s*$/.test(prefix) && !operators.includes(previous)
  const entries = expectsOperator ? operators.filter(op => op !== 'not') : [...ids, 'not']
  return entries.map(label => ({ label, insertText: label === '->' ? '-&gt; ' : label, range,
    kind: ids.includes(label) ? kinds.Reference : kinds.Operator }))
}

function getTagSuggestions(context, position, languages) {
  const { token, parent, text, after } = context
  const kinds = languages.CompletionItemKind
  const nameSuffix = after.match(/^[\w:.-]*/)[0]
  const remainder = after.slice(nameSuffix.length)
  const nameRange = tokenRange(position, token.name, nameSuffix)
  if (token.closing) {
    if (!parent) return []
    const finish = remainder.startsWith('>') ? '' : '>'
    const parentLineStart = text.lastIndexOf('\n', parent.start - 1) + 1
    const parentIndent = text.slice(parentLineStart, parent.start)
    const currentIndent = context.before.match(/^(\s*)<\//)?.[1]
    const additionalTextEdits = currentIndent != null && /^\s*$/.test(parentIndent) && currentIndent !== parentIndent
      ? [{ range: editorRange(position, 0, currentIndent.length), text: parentIndent }] : undefined
    return [{ label: parent.name, kind: kinds.Property, insertText: parent.name + finish,
      range: nameRange, additionalTextEdits }]
  }
  let allowed = parent ? rulesetTags[parent.name]?.children || [] : ['root']
  if (parent?.name === 'checklist' && parent.attrs.condition && context.stack.at(-2)?.name === 'rule') {
    allowed = [...allowed, 'iterator']
  }
  const range = remainder.startsWith('>') ? tokenRange(position, token.name, nameSuffix + '>') : nameRange
  const following = remainder.startsWith('>') ? nextToken(text, context.offset + nameSuffix.length + 1) : null
  return allowed.map(label => {
    const rule = rulesetTags[label]
    const editingTag = /^\s+[\w:.-]|^\s*\/>/.test(remainder) || (following?.closing && following.name === label)
    const body = rule.children ? '\n\t$0\n' : rule.body || '$0'
    return {
      label, kind: kinds.Property, range: editingTag ? nameRange : range,
      insertText: editingTag ? label : label + (rule.template || '') + '>' + body + '</' + label + '>',
      insertTextRules: languages.CompletionItemInsertTextRule.InsertAsSnippet,
    }
  })
}

function getAttributeSuggestions(context, position, fieldKeys, languages) {
  const { token, after, stack, text } = context
  const rule = rulesetTags[token.name]
  if (!rule || token.closing) return []
  const kinds = languages.CompletionItemKind
  const attrText = token.raw.slice(token.name.length)
  if (token.quote) {
    const attribute = text.slice(token.start, token.quoteStart).match(/([\w:.-]+)\s*=\s*$/)
    if (!attribute) return []
    const [, key] = attribute
    let prefix = context.before.slice(Math.max(0, context.before.length - (context.offset - token.quoteStart - 1)))
    let suffix = after.split(token.quote)[0]
    if (key === 'group_by') {
      prefix = prefix.split(',').at(-1)
      suffix = suffix.split(',')[0]
    }
    if (key === 'condition' && token.name === 'checklist') {
      const parent = nextToken(text, token.start)
      if (parent?.end == null) return []
      const range = tokenRange(position, prefix.match(/[\w-]*$/)[0], suffix.match(/^[\w-]*/)[0])
      return conditionItems({ ...context, before: prefix }, range, kinds, parent, checks, ['and', 'or', 'not'])
    }
    const range = tokenRange(position, prefix.trimStart(), suffix.trimEnd())
    if (fieldAttributes.has(key)) {
      const suggestions = addFields(fieldKeys, range, kinds)
      if (key === 'field' && token.name === 'append' && stack.at(-1)?.name === 'event') {
        return [{ label: '_@key', kind: kinds.Reference, insertText: '_@', range,
          documentation: 'Write to sequence context for later events.' }]
      }
      if (key === 'field' && ['append', 'modify'].includes(token.name) &&
          nextToken(text, token.start)?.attrs?.type === 'PLUGIN') {
        suggestions.push({ label: '_$ORIDATA', kind: kinds.Reference, insertText: '_$ORIDATA', range,
          documentation: 'Use the plugin’s object result to update the event.' })
      }
      return suggestions
    }
    return (rule.values?.[key] || []).map(label => {
      const comparison = token.name === 'check' && key === 'type'
      const folded = label.startsWith('NCS_')
      const description = checkTypeDescriptions[folded ? label.slice(4) : label]
      return { label, kind: kinds.EnumMember, insertText: label, range,
        documentation: comparison ? description + (folded ? ' (case-insensitive)' : '') : undefined }
    })
  }

  const part = attrText.match(/(?:^|\s)([\w:.-]*)$/)
  if (!part || /=\s*$/.test(attrText)) return []
  const suffix = after.match(/^[\w:.-]*/)[0]
  const hasValue = /^\s*=/.test(after.slice(suffix.length))
  const fullTag = nextToken(text, token.start)
  const attrs = fullTag?.attrs || attributes(attrText)
  const existing = new Set(Object.keys(attrs))
  if (hasValue) existing.delete(part[1] + suffix)
  const values = rule.values || {}
  const range = tokenRange(position, part[1], suffix)
  return rule.attributes.filter(label => {
    if (existing.has(label)) return false
    if (token.name === 'check' && attrs.type === 'PLUGIN') {
      return !['field', 'logic', 'delimiter'].includes(label)
    }
    return true
  }).map(label => ({
    label, kind: kinds.Property, range,
    documentation: attributeDescriptions[label],
    insertText: hasValue ? label : label + '="$0"',
    insertTextRules: languages.CompletionItemInsertTextRule.InsertAsSnippet,
    command: !hasValue && (values[label] || fieldAttributes.has(label) || label === 'condition')
      ? { id: 'editor.action.triggerSuggest', title: 'Suggest attribute values' } : undefined,
  }))
}

function pluginElement(parent) {
  return parent && (parent.name === 'plugin' ||
    (['check', 'append', 'modify'].includes(parent.name) && parent.attrs.type === 'PLUGIN'))
}

function pluginCall(context) {
  if (context.token || !pluginElement(context.parent)) return null
  const content = context.text.slice(context.parent.end, context.offset)
  const start = content.match(context.parent.name === 'check'
    ? /^\s*!?\s*([A-Za-z_]\w*)\s*\(/ : /^\s*([A-Za-z_]\w*)\s*\(/)
  if (!start) return null
  let quote = ''
  let index = 0
  for (let i = start[0].length; i < content.length; i++) {
    const char = content[i]
    if (quote) {
      if (char === '\\') i++
      else if (char === quote) quote = ''
    } else if (char === "'" || char === '"') quote = char
    else if (char === ',') index++
    else if (char === '(' || char === ')') return null
  }
  return { name: start[1], index, quote }
}

function pluginParameters(plugin) {
  return Array.isArray(plugin?.parameters) ? plugin.parameters : []
}

function availablePlugins(catalog, check) {
  return catalog.filter(plugin => plugin.type !== 'new' && plugin.status !== 'error' &&
    /^[A-Za-z_]\w*$/.test(plugin.id) && (!check || plugin.returnType === 'bool'))
}

function parameterLabel(param) {
  return param.name + ': ' + param.type + (param.required ? '' : ' (optional)')
}

function parameterDefault(param) {
  if (param.type === 'bool') return 'true'
  if (/^(u?int\d*|byte|rune)$/.test(param.type)) return '0'
  if (/^float\d*$/.test(param.type)) return '0.0'
  return /^[A-Za-z_]\w*$/.test(param.name) && !booleans.includes(param.name) ? param.name : 'field'
}

function getPluginSuggestions(context, position, fieldKeys, catalog, languages) {
  const kinds = languages.CompletionItemKind
  const call = pluginCall(context)
  const range = tokenRange(position, context.before.match(fieldToken)?.[0] || '', context.after.match(fieldTokenSuffix)?.[0] || '')
  if (call) {
    if (call.quote) return []
    const params = pluginParameters(catalog.find(plugin => plugin.id === call.name))
    const last = params.at(-1)
    const active = params[call.index] || (last?.type.startsWith('...') ? last : null)
    const suggestions = addFields(fieldKeys.filter(field => /^[A-Za-z_][\w.\\]*$/.test(field)), range, kinds)
    suggestions.push({ label: '_$ORIDATA', kind: kinds.Variable, insertText: '_$ORIDATA', range, documentation: 'Original event data' })
    if (active?.type.replace(/^\.\.\./, '') === 'bool') {
      suggestions.push(...booleans.map(label => ({ label, kind: kinds.EnumMember, insertText: label, range })))
    }
    return suggestions
  }
  const content = context.text.slice(context.parent.end, context.offset)
  if (!/^\s*!?\s*\w*$/.test(content)) return []
  const suffix = context.after.match(/^\w*/)[0]
  const hasArgs = /^\s*\(/.test(context.after.slice(suffix.length))
  return availablePlugins(catalog, context.parent.name === 'check').map(plugin => {
    const params = pluginParameters(plugin)
    const args = params.filter(param => param.required).map((param, index) =>
      '${' + (index + 1) + ':' + snippetEscape(parameterDefault(param)) + '}')
    return {
      label: plugin.id + '(' + params.map(param => param.name).join(', ') + ')',
      filterText: plugin.id, detail: plugin.returnType, documentation: params.map(parameterLabel).join('\n'),
      kind: kinds.Function, insertText: hasArgs ? plugin.id : plugin.id + '(' + args.join(', ') + ')$0', range,
      insertTextRules: languages.CompletionItemInsertTextRule.InsertAsSnippet,
    }
  })
}

export function rulesetSuggestions(model, position, fieldKeys, plugins, languages) {
  const context = positionContext(model, position)
  const { token, parent, before, after, stack } = context
  if (token?.ignored) return []
  const scopedFields = fieldsInScope(fieldKeys, stack)
  if (token) {
    if (/^\/?[\w:.-]*$/.test(token.raw)) return getTagSuggestions(context, position, languages)
    return getAttributeSuggestions(context, position, scopedFields, languages)
  }
  if (!parent) return []
  if (pluginElement(parent)) return getPluginSuggestions(context, position, scopedFields, plugins, languages)

  const kinds = languages.CompletionItemKind
  const range = tokenRange(position, before.match(fieldToken)?.[0] || '', after.match(fieldTokenSuffix)?.[0] || '')
  if (parent.name === 'condition' && stack.at(-2)?.name === 'sequence') {
    return conditionItems(context, range, kinds, stack.at(-2), ['event'], ['and', 'or', 'not', '->'])
  }
  if (parent.name === 'del') return addFields(scopedFields, range, kinds)
  if (['check', 'append'].includes(parent.name)) {
    const suggestions = addFields(scopedFields, range, kinds, '_$')
    if (stack.some(tag => tag.name === 'event')) {
      suggestions.push({ label: '_@key', kind: kinds.Reference, insertText: '_@', range,
        documentation: 'Read a value saved by an earlier sequence event.' })
    }
    return suggestions
  }
  return []
}

export function rulesetSignatureHelp(model, position, catalog) {
  const context = positionContext(model, position)
  const call = pluginCall(context)
  if (!call) return null
  const plugin = availablePlugins(catalog, context.parent.name === 'check').find(item => item.id === call.name)
  const params = pluginParameters(plugin)
  if (!plugin || !params.length) return null

  const parameters = params.map(param => ({ label: parameterLabel(param),
    documentation: 'Use an event field or a literal of type ' + param.type + '.' }))
  const activeParameter = Math.min(call.index, parameters.length - 1)
  return {
    value: {
      signatures: [{ label: plugin.id + '(' + parameters.map(param => param.label).join(', ') + ')', parameters }],
      activeSignature: 0,
      activeParameter,
    },
    dispose() {},
  }
}

// Indent structural XML lines without rewriting rule values, attributes, comments, or CDATA.
export function formatRulesetIndentation(source, unit) {
  const lines = source.split('\n')
  const lengths = lines.map(line => line.length)
  const stack = []
  let line = 0
  let lineStart = 0
  let offset = 0
  for (let tag; (tag = nextToken(source, offset)); offset = tag.end) {
    if (tag.end == null) return source
    if (tag.ignored) continue
    while (lineStart + lengths[line] < tag.start) {
      lineStart += lengths[line] + 1
      line++
    }

    const atTagStart = /^\s*$/.test(source.slice(lineStart, tag.start))
    const scalar = stack.length && !rulesetTags[stack.at(-1)]?.children
    if (tag.closing) {
      if (stack.at(-1) !== tag.name) return source
      stack.pop()
    }
    if (atTagStart && !scalar) {
      lines[line] = unit.repeat(stack.length) + lines[line].trimStart()
    }
    if (!tag.closing && !tag.selfClosing) stack.push(tag.name)
  }
  return stack.length ? source : lines.join('\n')
}
