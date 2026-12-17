import assert from 'node:assert/strict'
import test from 'node:test'
import { componentYamlSuggestions } from '../src/editor/componentYaml.js'
import { rulesetSuggestions, rulesetSignatureHelp } from '../src/editor/rulesetCompletions.js'
import { goPluginSuggestions } from '../src/editor/goCompletions.js'
import { formatDocumentIndentation } from '../src/editor/documentIndentation.js'
import { configureEditorLanguages } from '../src/editor/languageConfig.js'

const languages = {
  CompletionItemKind: {},
  CompletionItemInsertTextRule: { InsertAsSnippet: 4 },
}
const fields = ['event.source.ip', 'literal\\.dot', 'processes.#_0.name']
const plugins = [
  { id: 'matchText', type: 'yaegi', returnType: 'bool', parameters: [
    { name: 'text', type: 'string', required: true },
    { name: 'strict', type: 'bool', required: true },
    { name: 'extras', type: '...interface{}', required: false },
  ] },
  { id: 'lookup', type: 'local', returnType: 'interface{}', parameters: [{ name: 'score', type: 'float64', required: true }] },
  { id: 'unapplied', type: 'new', returnType: 'bool', parameters: [] },
]
const catalog = type => ({
  inputs: [{ id: 'audit.production' }],
  outputs: [{ id: 'archive' }],
  plugins,
  skills: [{ id: 'triage' }],
  rulesets: [{ id: 'review' }, { id: 'draft', type: 'new' }],
})[type] || []

function fixture(marked) {
  const offset = marked.indexOf('¦')
  assert.notEqual(offset, -1, 'Mark the test cursor with ¦')
  const text = marked.replace('¦', '')
  const prefix = text.slice(0, offset).split('\n')
  const lines = text.split('\n')
  const position = { lineNumber: prefix.length, column: prefix.at(-1).length + 1 }
  const model = {
    getValue: () => text,
    getLinesContent: () => lines,
    getLineContent: line => lines[line - 1],
    getOffsetAt: () => offset,
    getWordAtPosition: () => {
      const line = lines[position.lineNumber - 1]
      const left = line.slice(0, position.column - 1).match(/\w*$/)[0]
      const right = line.slice(position.column - 1).match(/^\w*/)[0]
      return { startColumn: position.column - left.length, endColumn: position.column + right.length }
    },
  }
  return { model, position, lines }
}

function yaml(marked, type) {
  const { model, position } = fixture(marked)
  return componentYamlSuggestions(model, position, type, catalog, languages)
}

function xml(marked) {
  const { model, position } = fixture(marked)
  return rulesetSuggestions(model, position, fields, plugins, languages)
}

function replace(marked, suggestion) {
  assert(suggestion, 'Expected a completion item')
  const { lines } = fixture(marked)
  const { startLineNumber, startColumn, endColumn } = suggestion.range
  const line = lines[startLineNumber - 1]
  lines[startLineNumber - 1] = line.slice(0, startColumn - 1) + suggestion.insertText + line.slice(endColumn - 1)
  return lines.join('\n')
}

const named = (items, label) => items.find(item => item.label === label)
const labels = items => items.map(item => item.label)

test('connector YAML scopes keys to the declared driver, nests settings, and keeps existing keys', () => {
  assert.deepEqual(labels(yaml('type: clickhouse\n¦', 'output')), ['clickhouse'])
  assert.deepEqual(labels(yaml('type: kafka_azure\n¦', 'input')), ['kafka', 'grok_pattern', 'grok_field'])
  assert.deepEqual(labels(yaml('type: clickhouse\nclickhouse:\n  tls:\n    enable: true\n    ¦', 'output')),
    ['insecure_skip_verify', 'ca_file', 'cert_file', 'key_file'])
  const offset = 'type: kafka\nkafka:\n  offset_reset: "la¦test" # keep'
  assert.equal(replace(offset, named(yaml(offset, 'input'), 'latest')),
    'type: kafka\nkafka:\n  offset_reset: "latest" # keep')
  assert.deepEqual(labels(yaml('type: aliyun_sls\naliyun_sls:\n  cursor_position: ¦', 'input')),
    ['BEGIN_CURSOR', 'END_CURSOR', 'SPECIAL_TIMER_CURSOR'])
})

test('Project completion enforces arrow direction and replaces a complete dotted ID', () => {
  const flow = 'content: |\n  INPUT.audit.p¦rev -> OUTPUT.archive'
  assert.equal(replace(flow, yaml(flow, 'project')[0]), 'content: |\n  INPUT.audit.production -> OUTPUT.archive')
  assert.deepEqual(labels(yaml('content: |\n  ¦', 'project')), ['INPUT.', 'RULESET.', 'AGENT.'])
  assert.deepEqual(labels(yaml('content: |\n  INPUT.audit.production -> ¦', 'project')), ['RULESET.', 'AGENT.', 'OUTPUT.'])
  assert.deepEqual(labels(yaml('content: |\n  INPUT.audit.production ¦', 'project')), ['->'])
  assert.deepEqual(labels(yaml('content: INPUT.audit.production -> OUTPUT.¦', 'project')), ['archive'])
  assert.deepEqual(yaml('content: |\n  # INPUT.¦', 'project'), [])
})

test('Agent lists resolve catalog entries and Skill literal blocks remain freeform', () => {
  const tools = 'tools: [matchText, look¦up, "other, tool"]'
  assert.equal(replace(tools, named(yaml(tools, 'agent'), 'lookup')), 'tools: [matchText, lookup, "other, tool"]')
  const multilineTools = 'tools: [\n  matchText,\n  look¦up,\n]'
  assert.equal(replace(multilineTools, named(yaml(multilineTools, 'agent'), 'lookup')),
    'tools: [\n  matchText,\n  lookup,\n]')
  assert.deepEqual(labels(yaml('skills:\n- tri¦', 'agent')), ['triage'])
  assert.deepEqual(yaml('system_prompt: |\n  tools: [¦', 'agent'), [])
  assert.deepEqual(yaml('content: |\n  descript¦', 'skills'), [])
  assert.deepEqual(labels(yaml('¦', 'skills')), ['description', 'content'])
})

test('Ruleset XML uses the active tag and accepts only children or unused attributes of that tag', () => {
  const checklist = '<root><rule><checklist><¦></checklist></rule></root>'
  const check = named(xml(checklist), 'check')
  assert.match(replace(checklist, check), /<checklist><check type=.*<\/check><\/checklist>/)
  assert.deepEqual(labels(xml(checklist)), ['check', 'threshold'])
  assert.deepEqual(labels(xml('<root><rule><sequence within="1m" ¦>')), ['group_by', 'local_cache'])
  assert.deepEqual(labels(xml('<root><rule><mask ¦ field="message">')), ['pattern'])
  assert.deepEqual(xml('<root><!-- <rule><¦ -->'), [])
  assert.deepEqual(xml('<root><rule><![CDATA[<¦]]>'), [])
  assert.deepEqual(labels(xml('<root><rule><check type="EQU">mat¦</check><plugin>matchText(text, true)</plugin>')),
    fields.map(field => '_$' + field))
})

test('Ruleset conditions resolve IDs within the owning element', () => {
  assert.deepEqual(labels(xml('<root><rule><checklist condition="sn¦"><check id="seen"/><threshold id="named"/><threshold /></checklist>')),
    ['seen', 'named', 'threshold_1', 'not'])
  assert.deepEqual(labels(xml('<root><rule><checklist condition="seen a¦"><check id="seen"/></checklist>')), ['and', 'or'])
  assert.deepEqual(labels(xml('<root><rule><sequence><event id="a"/><event id="b"/><condition>a -&gt; ¦</condition></sequence>')),
    ['a', 'b', 'not'])
})

test('Ruleset field replacement preserves XML quoting, adjacent paths, and iterator scope', () => {
  const group = '<root><rule><threshold\n group_by="literal\\.dot, event.so¦urce.old, other" />'
  assert.equal(replace(group, named(xml(group), 'event.source.ip')),
    '<root><rule><threshold\n group_by="literal\\.dot, event.source.ip, other" />')
  assert.deepEqual(labels(xml('<root><rule><iterator field="processes" variable="item"><check field="¦"/>')), ['item', 'item.name'])
  const call = '<root><rule><plugin>lookup(event.s¦ource.old)</plugin>'
  assert.equal(replace(call, named(xml(call), 'event.source.ip')), '<root><rule><plugin>lookup(event.source.ip)</plugin>')
})

test('Ruleset plugin snippets use server signatures, preserve existing arguments, and track quoted commas', () => {
  const newCall = '<root><rule><check type="PLUGIN">!mat¦</check>'
  const result = xml(newCall)
  assert.deepEqual(labels(result), ['matchText(text, strict, extras)'])
  assert.equal(result[0].insertText, 'matchText(${1:text}, ${2:true})$0')
  assert.equal(result[0].insertTextRules, 4)
  const old = '<root><rule><check type="PLUGIN">!old¦Name("a,b", true)</check>'
  assert.equal(replace(old, xml(old)[0]), '<root><rule><check type="PLUGIN">!matchText("a,b", true)</check>')
  const arg = '<root><rule><check type="PLUGIN">!matchText("a,b", fal¦se)</check>'
  const { model, position } = fixture(arg)
  const signature = rulesetSignatureHelp(model, position, plugins).value
  assert.equal(signature.activeParameter, 1)
  assert.equal(signature.signatures[0].parameters[1].label, 'strict: bool')
  assert.equal(replace(arg, named(xml(arg), 'true')), '<root><rule><check type="PLUGIN">!matchText("a,b", true)</check>')
  assert.deepEqual(xml('<root><rule><plugin>lookup("event.s¦ource")</plugin>'), [])
})

test('Go import and member completion replace suffixes and skip comments and raw strings', () => {
  const go = marked => {
    const { model, position } = fixture(marked)
    return goPluginSuggestions(model, position, languages).suggestions
  }
  const fullImport = 'package plugin\nimport (\n  "encoding/ba¦d"\n)'
  assert.equal(replace(fullImport, named(go(fullImport), '"encoding/base64"')),
    'package plugin\nimport (\n  "encoding/base64"\n)')
  assert.equal(named(go('package plugin\nfunc f() {\n  hubredis.SetN¦X\n}'), 'hubredis.SetNX').range.endColumn, 17)
  assert.deepEqual(go('package plugin\n// hubredis.Set¦'), [])
  assert.deepEqual(go('package plugin\nvar note = `example\nhubredis.Set¦\n`'), [])
  assert(named(go('package plugin\nEv¦'), 'Eval interface'))
  assert(!named(go('package plugin\nfunc f() {\n  Ev¦\n}'), 'Eval interface'))
})

test('XML Enter distinguishes new elements from inline and self-closing ones', () => {
  const configs = {}
  configureEditorLanguages({
    IndentAction: { Indent: 1, IndentOutdent: 2 },
    setLanguageConfiguration: (language, config) => { configs[language] = config },
  })
  const xmlAction = (before, after) => configs.xml.onEnterRules.find(rule =>
    rule.beforeText.test(before) && (!rule.afterText || rule.afterText.test(after)))?.action.indentAction
  assert.equal(xmlAction('  <rule id="r">', '</rule>'), 2)
  assert.equal(xmlAction('  <rule id="r">', ''), 1)
  assert.equal(xmlAction('  <check field="event"/>', ''), undefined)
  assert.equal(xmlAction('  <check field="event">foo</check>', ''), undefined)
})

test('smart indentation preserves XML scalar content, YAML prompts and Go raw strings', () => {
  const xmlSource = '<root>\n  <rule>\n       <mask field="token"><![CDATA[<keep>\n  value]]></mask>\n  </rule>\n</root>'
  assert.equal(formatDocumentIndentation('xml', xmlSource, '  '),
    '<root>\n  <rule>\n    <mask field="token"><![CDATA[<keep>\n  value]]></mask>\n  </rule>\n</root>')
  const yamlSource = 'system_prompt: |\n   Example:  \n     Keep this indentation\nreasoning_mode: enabled'
  assert.equal(formatDocumentIndentation('yaml', yamlSource, '  '), yamlSource)
  const goSource = 'package plugin\nfunc f() {\n a := `{\n literal\n }`\n  if true {\n x()\n}\n}'
  assert.equal(formatDocumentIndentation('go', goSource, '  '),
    'package plugin\nfunc f() {\n  a := `{\n literal\n }`\n  if true {\n    x()\n  }\n}')
})

test('Agent limits, read-only plugins and nested output schema', () => {
  const root = yaml('¦', 'agent')
  for (const key of ['writable_rulesets', 'allow_auto_apply', 'force_final', 'tool_timeout', 'tool_concurrency', 'read_only_tools', 'max_retries',
    'max_context_bytes', 'max_total_tokens', 'max_tool_result_bytes', 'output_schema']) {
    assert(named(root, key)?.documentation, key)
  }
  assert.deepEqual(labels(yaml('writable_rulesets: [¦]', 'agent')), ['review'])
  assert.deepEqual(labels(yaml('allow_auto_apply: ¦', 'agent')), ['true', 'false'])
  assert.deepEqual(labels(yaml('force_final: ¦', 'agent')), ['true', 'false'])
  assert.deepEqual(labels(yaml('max_retries: ¦', 'agent')), ['1', '0', '2', '3'])
  const { model, position } = fixture('read_only_tools: [¦]')
  const choices = componentYamlSuggestions(model, position, 'agent',
    () => [...plugins, { id: 'addRule' }, { id: 'suppressOnce' }, { id: 'suppress' }], languages)
  assert.deepEqual(labels(choices), ['matchText', 'lookup'])
  const schema = 'output_schema:\n  '
  assert.deepEqual(labels(yaml(schema + 'type: ¦', 'agent')), ['object'])
  assert(!named(yaml(schema + '¦', 'agent'), 'tools'))
  assert(named(yaml(schema + 'properties:\n    score:\n      type: ¦', 'agent'), 'integer'))
  assert(named(yaml(schema + 'properties:\n    tags:\n      items:\n        ¦', 'agent'), 'type'))
})

test('A rule checklist can reference a single-check iterator without leaking per-item IDs', () => {
  const items = '<iterator><check id="item"/></iterator><check id="direct"/>' +
    '<iterator><check id="a"/><check id="b"/></iterator>' +
    '<iterator><check id="c"/><threshold/></iterator>'
  assert.deepEqual(labels(xml('<root><rule><checklist condition="¦">' + items + '</checklist>')),
    ['item', 'direct', 'not'])
  assert.deepEqual(labels(xml('<root><rule><checklist condition="item"><¦>')), ['check', 'threshold', 'iterator'])
  assert.deepEqual(labels(xml('<root><rule><iterator><checklist condition="item"><¦>')), ['check', 'threshold'])
  assert.deepEqual(labels(xml('<root><rule><sequence><event><checklist condition="¦">' + items + '</checklist>')),
    ['direct', 'not'])
})

test('Rule checklist suggests named rule-level operands from its own rule', () => {
  const rule = '<root><rule><threshold id="before"/><checklist condition="¦"><check id="local"/></checklist>' +
    '<threshold/><threshold id="after"/><checklist><threshold id="nested"/></checklist>' +
    '</rule><rule><threshold id="outside"/></rule></root>'
  assert.deepEqual(labels(xml(rule)), ['local', 'before', 'after', 'not'])
  assert.deepEqual(labels(xml('<root><rule><threshold id="before"/><iterator><checklist condition="¦"></checklist>')), ['not'])
})

test('Rule checklist suggests rule-level checks and single-check iterators', () => {
  // A rule-level <check> becomes an operand when its ID is referenced, so it is
  // offered next to the thresholds. Only iterators with a single check expose a
  // referenceable ID.
  const rule = '<root><rule>' +
    '<check id="guard" type="EQU" field="a">1</check>' +
    '<check type="EQU" field="anonymous"/>' +
    '<iterator type="ANY" field="items" variable="it"><check id="ready" type="EQU" field="it">ok</check></iterator>' +
    '<iterator type="ANY" field="others" variable="o"><check id="a"/><check id="b"/></iterator>' +
    '<checklist condition="¦"><check id="local"/></checklist>' +
    '</rule></root>'
  assert.deepEqual(labels(xml(rule)), ['local', 'guard', 'ready', 'not'])
})

test('Local IDs shadow only their own checklist and ambiguous guards are not suggested', () => {
  const rule = '<root><rule><threshold id="rate"/><checklist condition="rate"><check id="rate"/></checklist>' +
    '<checklist condition="¦"><check id="ok"/>' +
    '<iterator><check id="private"/></iterator><iterator><check id="private"/></iterator></checklist>' +
    '<check id="duplicate"/><threshold id="duplicate"/></rule></root>'
  assert.deepEqual(labels(xml(rule)), ['ok', 'rate', 'not'])
})
