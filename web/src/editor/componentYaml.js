import { editorRange } from './completionRange.js'

// Component config keys mirror the YAML tags in the Go config structs.
const values = (...choices) => ({ choices })
const list = (components, choices = []) => ({ list: true, components, choices })
const block = fields => ({ fields })
const literal = { literal: true }

const boolean = values('true', 'false')
const kafkaTypes = ['kafka', 'kafka_azure', 'kafka_aws']
const kafka = {
  brokers: list(),
  topic: {},
  compression: values('none', 'snappy', 'gzip', 'lz4', 'zstd'),
  sasl: block({
    enable: boolean, mechanism: values('plain', 'scram-sha256', 'scram-sha512', 'oauth'),
    username: {}, password: {}, realm: {}, keytab_path: {}, kerberos_config_path: {},
    service_name: {}, token_url: {}, client_id: {}, client_secret: {}, scopes: list(),
  }),
  tls: block({ cert_path: {}, key_path: {}, ca_file_path: {}, skip_verify: boolean }),
}
const sls = { endpoint: {}, access_key_id: {}, access_key_secret: {}, project: {}, logstore: {} }

const outputSchema = {
  type: values('object', 'string', 'number', 'integer', 'boolean', 'array', 'null'),
  properties: { fields: {}, propertyMap: true },
  required: list(), additionalProperties: boolean, description: {}, enum: list(),
  minimum: {}, maximum: {}, pattern: {},
}
outputSchema.items = block(outputSchema)
const writes = new Set(['addRule', 'suppress', 'suppressOnce'])

const schemas = {
  input: {
    type: values(...kafkaTypes, 'aliyun_sls'),
    kafka: block({
      ...kafka, group: {}, offset_reset: values('earliest', 'latest', 'none'),
      balancer: values('CooperativeSticky', 'Sticky', 'Range', 'RoundRobin', 'RangeAndCooperativeSticky',
        'RangeAndRoundRobin', 'StickyAndCooperativeSticky', 'RoundRobinAndCooperativeSticky'),
    }),
    aliyun_sls: block({
      ...sls, consumer_group_name: {}, consumer_name: {},
      cursor_position: values('BEGIN_CURSOR', 'END_CURSOR', 'SPECIAL_TIMER_CURSOR'), cursor_start_time: {}, query: {},
    }),
    grok_pattern: {}, grok_field: {},
  },
  output: {
    type: values(...kafkaTypes, 'elasticsearch', 'aliyun_sls', 'clickhouse', 'print'),
    kafka: block({ ...kafka, key: {}, idempotent: boolean, linger_dur: {} }),
    elasticsearch: block({
      hosts: list(), index: {}, version: values('v7', 'v8', 'v9'), batch_size: {}, flush_dur: {},
      auth: block({ type: values('basic', 'api_key', 'bearer'), username: {}, password: {}, api_key: {}, token: {} }),
    }),
    clickhouse: block({
      hosts: list(), database: {}, table: {}, batch_size: {}, flush_dur: {},
      auth: block({ username: {}, password: {} }),
      tls: block({ enable: boolean, insecure_skip_verify: boolean, ca_file: {}, cert_file: {}, key_file: {} }),
    }),
    aliyun_sls: block({
      ...sls, topic: {}, source: {}, shard_hash: {}, topic_field: {}, source_field: {}, shard_hash_field: {},
      batch_count: {}, batch_size_bytes: {}, linger_dur: {},
    }),
  },
  project: { content: literal },
  agent: {
    model: {}, temperature: {}, max_tokens: values('4096'),
    token_limit_param: values('max_tokens', 'max_completion_tokens', 'auto'),
    system_prompt: literal, skills: list('skills'), tools: list('plugins', ['all']),
    max_rounds: { ...values('5'), documentation: 'Model turns per event, including final output and any correction.' },
    timeout: values('60s'), concurrency: values('1', '2', '4', '8'),
    writable_rulesets: { ...list('rulesets'), documentation: 'Exact Ruleset IDs allowed for addRule. An empty list disables it. Requires tools permission.' },
    allow_auto_apply: { ...boolean, documentation: 'Set false for manual approval. Tests only validate addRule and never save changes.' },
    force_final: { ...boolean, documentation: 'Reserve the last turn for JSON without tools. Default true.' },
    tool_timeout: { ...values('5s', '10s', '30s'), documentation: 'Deadline per tool, including queue time. Defaults to the event deadline.' },
    tool_concurrency: { ...values('1', '2', '4', '8'), documentation: 'Concurrent read-only calls per event, 1–32. Default 1.' },
    read_only_tools: { ...list('plugins'), exclude: writes, documentation: 'Plugins safe to run concurrently and reuse within an event. Must also be enabled in tools.' },
    max_tool_result_bytes: { ...values('0', '8192'), documentation: 'Truncate each tool reply at this many UTF-8 bytes. 0 disables.' },
    max_context_bytes: { ...values('0', '65536'), documentation: 'Limit serialized messages by removing older complete turns. 0 disables.' },
    max_total_tokens: { ...values('0', '16384'), documentation: 'Per-event budget based on provider usage. 0 disables.' },
    max_retries: { ...values('1', '0', '2', '3'), documentation: 'Extra attempts per model request for transient failures. Tools are never retried here.' },
    output_schema: { ...block({ ...outputSchema, type: values('object') }), documentation: 'Validate the final JSON object locally. One correction if a turn remains.' },
    reasoning_mode: values('disabled', 'enabled', 'auto'), reasoning_budget_tokens: {}, memory_notes: list(),
  },
  skill: { description: {}, content: literal },
}

const mapping = /^( *)([\w-]+):(?=\s|$)\s*(.*)$/
const blockScalar = /^[|>][1-9+-]{0,2}$/

// Return the current scalar and its delimiters without treating quoted # and commas as syntax.
function scanLine(line, depth = 0) {
  let quote = ''
  let itemStart = 0
  let comment = line.length
  for (let i = 0; i < line.length; i++) {
    const char = line[i]
    if (quote) {
      if ((char === '\\' && quote === '"') || (char === "'" && line[i + 1] === "'" && quote === "'")) i++
      else if (char === quote) quote = ''
    } else if ((char === "'" || char === '"') && (i === 0 || /[\s\[:,]/.test(line[i - 1]))) {
      quote = char
    } else if (char === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
      comment = i
      break
    } else if (char === '[' || char === '{') {
      depth++
      if (depth === 1) itemStart = i + 1
    } else if (char === ']' || char === '}') {
      depth--
    } else if (char === ',' && depth === 1) {
      itemStart = i + 1
    }
  }
  return { comment, depth, itemStart }
}

function yamlContext(lines, lineIndex, before, root) {
  const parents = [{ indent: -1, fields: root, index: -1 }]
  let flow = null
  for (let index = 0; index <= lineIndex; index++) {
    const line = index === lineIndex ? before : lines[index]
    if (index !== lineIndex && (!line.trim() || /^\s*#/.test(line))) continue
    if (flow) {
      const scanned = scanLine(line, flow.depth)
      if (index === lineIndex) return { flow: scanned, entry: flow.entry }
      flow = scanned.depth > 0 ? { entry: flow.entry, depth: scanned.depth } : null
      continue
    }
    const indent = line.match(/^ */)[0].length
    const sameIndentItem = /^ *-(?: |$)/.test(line)
    while (parents.length > 1) {
      const parent = parents.at(-1)
      if (indent > parent.indent || (parent.entry?.list && indent === parent.indent && sameIndentItem)) break
      parents.pop()
    }

    const parent = parents.at(-1)
    if (index === lineIndex) return parent
    if (parent.literal || parent.entry?.list) continue
    const [ , spaces, key, value ] = line.match(mapping) ?? []
    if (!key) continue
    const entry = parent.entry?.propertyMap ? block(outputSchema) : parent.fields?.[key]
    const scanned = scanLine(value)
    const scalar = value.slice(0, scanned.comment).trim()
    if (blockScalar.test(scalar)) {
      parents.push({ indent: spaces.length, literal: true, key, index })
    } else if (!scalar) {
      parents.push({ indent: spaces.length, fields: entry?.fields, entry, index })
    } else if (scanned.depth > 0 && /^[\[{]/.test(scalar)) {
      flow = { entry: scalar.startsWith('[') ? entry : null, depth: scanned.depth }
    }
  }
}

function yamlValue(text, start, position, choices, kind, stringValues) {
  const offset = position.column - 1
  const leading = text.slice(start, offset).match(/^\s*/)[0].length
  const valueStart = start + leading
  const quote = ['"', "'"].includes(text[valueStart]) ? text[valueStart] : ''
  // If the cursor precedes an existing quoted value, replace that value rather than nesting quotes.
  const contentStart = quote && offset > valueStart ? valueStart + 1 : valueStart
  const suffix = text.slice(offset)
  let end = offset + suffix.match(/^[^\s,\]#}]*/)[0].length
  if (quote) {
    const contents = text.slice(valueStart + 1)
    const close = quote === '"' ? contents.match(/^(?:\\.|[^"\\])*"/) : contents.match(/^(?:''|[^'])*'/)
    const closing = close ? valueStart + close[0].length : text.length
    if (offset > closing) return []
    end = closing + Number(Boolean(close) && offset === valueStart)
  }
  const range = editorRange(position, contentStart, end)
  return choices.map(label => ({
    label, kind, range,
    insertText: contentStart > valueStart
      ? (quote === '"' ? JSON.stringify(label).slice(1, -1) : label.replace(/'/g, "''"))
      : (/^[\w./-]+$/.test(label) && !(stringValues && /^(?:[-+.\d]|true$|false$|null$|~$)/i.test(label))
        ? label : JSON.stringify(label)),
  }))
}

function projectFlow(line, position, catalog, kinds, startOfValue = 0) {
  const offset = position.column - 1
  const before = line.slice(0, offset)
  if (/^\s*#/.test(line.slice(startOfValue))) return []
  const arrow = line.indexOf('->', startOfValue)
  if (arrow >= 0 && offset > arrow && offset <= arrow + 1) return []
  const destination = arrow >= 0 && offset >= arrow + 2
  const segmentStart = destination ? arrow + 2 : startOfValue
  const segmentEnd = destination || arrow < 0 ? line.length : arrow
  const prefix = before.slice(segmentStart)
  const start = segmentStart + prefix.match(/^\s*/)[0].length
  const end = Math.max(offset, segmentStart + line.slice(segmentStart, segmentEnd).trimEnd().length)
  const allowed = destination ? ['RULESET', 'AGENT', 'OUTPUT'] : ['INPUT', 'RULESET', 'AGENT']
  if (arrow < 0 && /^[ \t]*\w+\.[^\s]+[ \t]+$/.test(prefix)) {
    return [{
      label: '->', kind: kinds.Operator, insertText: '-> ', range: editorRange(position, offset, end),
      command: { id: 'editor.action.triggerSuggest', title: 'Suggest destination' },
    }]
  }
  const reference = before.slice(start).match(/^([A-Za-z]+)\s*\.\s*/)
  const range = editorRange(position, start, end)
  if (reference) {
    const type = reference[1].toUpperCase()
    if (!allowed.includes(type)) return []
    return (catalog(type.toLowerCase() + 's') || []).map(({ id }) => ({
      label: id, kind: kinds.Reference, range: editorRange(position, start + reference[0].length, end),
      insertText: id, detail: type,
    }))
  }
  return allowed.filter(type => type !== 'AGENT' || catalog('agents') !== null).map(type => ({
    label: type + '.', kind: kinds.Reference, insertText: type + '.', range,
    command: { id: 'editor.action.triggerSuggest', title: 'Suggest components' },
  }))
}

function siblingKeys(lines, parent, lineIndex, indent) {
  const keys = new Map()
  for (let i = parent.index + 1; i < lines.length; i++) {
    if (i === lineIndex) continue
    const match = lines[i].match(mapping)
    if (!match) continue
    if (match[1].length <= parent.indent) break
    if (match[1].length === indent) keys.set(match[2], match[3])
  }
  return keys
}

export function componentYamlSuggestions(model, position, componentType, catalog, languages) {
  const type = componentType.replace(/s$/, '')
  const schema = schemas[type]
  if (!schema) return []

  const lines = model.getLinesContent()
  const lineIndex = position.lineNumber - 1
  const line = lines[lineIndex]
  const offset = position.column - 1
  const before = line.slice(0, offset)
  const parent = yamlContext(lines, lineIndex, before, schema)
  const kinds = languages.CompletionItemKind
  if (parent.literal) {
    return type === 'project' && parent.key === 'content' ? projectFlow(line, position, catalog, kinds) : []
  }
  if (scanLine(before).comment !== before.length) return []

  function suggestValue(entry, start, isList) {
    if (!entry) return []
    const ids = isList && entry.components
      ? (catalog(entry.components) || []).filter(item => item.type !== 'new' && !entry.exclude?.has(item.id)).map(item => item.id)
      : []
    return yamlValue(line, start, position, isList ? ids : entry.choices || [],
      isList ? kinds.Reference : kinds.EnumMember, isList)
  }

  if (parent.flow) {
    return parent.flow.depth === 1 && parent.entry?.list
      ? suggestValue(parent.entry, parent.flow.itemStart, true) : []
  }

  if (parent.entry?.list) {
    const item = before.match(/^ *-\s*/)
    return item ? suggestValue(parent.entry, item[0].length, true) : []
  }

  const value = before.match(mapping)
  if (value) {
    const entry = parent.fields?.[value[2]]
    const start = before.indexOf(':') + 1
    const flow = scanLine(before.slice(start))
    if (type === 'project' && value[2] === 'content' && !/^\s*["'|>\[{]/.test(line.slice(start))) {
      const end = start + scanLine(line.slice(start)).comment
      return projectFlow(line.slice(0, end), position, catalog, kinds, start)
    }
    if (flow.depth > 0) return flow.depth === 1 && entry?.list && /^\s*\[/.test(before.slice(start))
      ? suggestValue(entry, start + flow.itemStart, true) : []
    if (/^\s*[\[{]/.test(before.slice(start))) return []
    return suggestValue(entry, start, false)
  }

  const key = before.match(/^( *)([\w-]*)$/)
  if (!key || !parent.fields) return []
  const suffix = line.slice(offset).match(/^[\w-]*/)[0]
  const hasColon = /^\s*:/.test(line.slice(offset + suffix.length))
  const range = editorRange(position, key[1].length, offset + suffix.length)
  const keys = siblingKeys(lines, parent, lineIndex, key[1].length)
  const configType = keys.get('type')?.match(/^["']?([\w-]+)/)?.[1]

  return Object.entries(parent.fields).filter(([label, entry]) => {
    if (keys.has(label)) return false
    if ((type === 'input' || type === 'output') && parent.index === -1 && configType && entry.fields) {
      return kafkaTypes.includes(configType) ? label === 'kafka' : label === configType
    }
    return true
  }).map(([label, entry]) => ({
    label, kind: kinds.Property, range, documentation: entry.documentation,
    insertText: hasColon ? label : label + (entry.literal ? ': |\n\t$0' : entry.fields ? ':\n\t$0' : ': '),
    insertTextRules: languages.CompletionItemInsertTextRule.InsertAsSnippet,
  }))
}
