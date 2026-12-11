import { dump, load } from 'js-yaml'
import { formatRulesetIndentation } from './rulesetCompletions.js'
import { scanGoLine } from './goSyntax.js'

function yamlIndentation(source, unit) {
  // Normalize regular block indentation only when the parsed YAML is identical.
  // Prompts, project flows, folded scalars, and comments keep their relative text.
  const base = [-1, 0]
  const levels = [...base]
  let literalIndent = null
  const formatted = source.split('\n').map(line => {
    if (!line.trim() || /^\s*#/.test(line)) return line
    const indent = line.match(/^ */)[0].length
    if (literalIndent !== null && indent > literalIndent) {
      return unit.repeat(levels.length - base.length) + ' '.repeat(indent - literalIndent) + line.slice(indent)
    }
    literalIndent = null
    while (levels.length > base.length && levels.at(-1) > indent) levels.pop()
    if (levels.at(-1) < indent) levels.push(indent)
    if (/^[^#]+:\s*[|>][+-]?(?:\s+#.*)?\s*$/.test(line)) literalIndent = indent
    return unit.repeat(levels.length - base.length) + line.slice(indent)
  }).join('\n')
  if (source === formatted) return source
  try {
    return dump(load(source)) === dump(load(formatted)) ? formatted : source
  } catch {
    return source
  }
}

function goIndentation(source, unit) {
  let state = ''
  const blocks = []
  return source.split('\n').map(line => {
    const insideLiteral = Boolean(state)
    const scanned = scanGoLine(line, state)
    state = ['`', '/*'].includes(scanned.state) ? scanned.state : ''
    const code = scanned.code.trim()
    const closes = code.match(/^[})\]]+/)?.[0].length || 0
    const caseLine = /^(?:case\b.+|default)\s*:\s*$/.test(code)
    let depth = blocks.slice(0, Math.max(0, blocks.length - closes))
      .reduce((sum, block) => sum + (block.caseBody ? 2 : 1), 0)
    if (caseLine) depth = Math.max(0, depth - Number(Boolean(blocks.at(-1)?.caseBody)) - 1)
    for (const char of code) {
      if ('{(['.includes(char)) blocks.push({ caseBody: false })
      else if ('})]'.includes(char)) blocks.pop()
    }
    if (caseLine && blocks.length) blocks.at(-1).caseBody = true
    return insideLiteral || !line.trim() ? line : unit.repeat(depth) + line.trimStart()
  }).join('\n')
}

export function formatDocumentIndentation(language, source, unit) {
  if (language === 'xml') return formatRulesetIndentation(source, unit)
  if (language === 'go') return goIndentation(source, unit)
  if (language === 'yaml') return yamlIndentation(source, unit)
  return source
}
