import yaml from 'js-yaml'

const componentTypes = new Set(['INPUT', 'OUTPUT', 'RULESET', 'AGENT'])

function readNode(endpoint) {
  const separator = endpoint.indexOf('.')
  if (separator === -1) return null
  const type = endpoint.slice(0, separator).trim().toUpperCase()
  const name = endpoint.slice(separator + 1).trim()
  return componentTypes.has(type) && name ? { id: `${type}.${name}`, type, name } : null
}

export function parseProjectGraph(raw) {
  const nodes = new Map()
  const edges = new Map()
  let incomplete = false

  if (typeof raw !== 'string' || !raw.trim()) return { nodes: [], edges: [], incomplete }

  try {
    const content = yaml.load(raw)?.content
    if (typeof content !== 'string') return { nodes: [], edges: [], incomplete: true }

    for (const line of content.split('\n')) {
      const trimmed = line.trim()
      if (!trimmed || trimmed.startsWith('#')) continue

      const parts = trimmed.split('->')
      const source = parts.length === 2 ? readNode(parts[0]) : null
      const target = parts.length === 2 ? readNode(parts[1]) : null
      if (!source || !target || source.type === 'OUTPUT' || target.type === 'INPUT') {
        incomplete = true
        continue
      }

      nodes.set(source.id, source)
      nodes.set(target.id, target)
      const id = JSON.stringify([source.id, target.id])
      edges.set(id, { id, source: source.id, target: target.id })
    }
  } catch {
    incomplete = true
  }

  return { nodes: [...nodes.values()], edges: [...edges.values()], incomplete }
}
