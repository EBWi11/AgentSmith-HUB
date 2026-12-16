export function formatUsage(usage) {
  const cached = usage.prompt_tokens_details?.cached_tokens
  return [
    Number.isFinite(usage.total_tokens) && `${usage.total_tokens} tokens`,
    Number.isFinite(usage.prompt_tokens) && `${usage.prompt_tokens} in`,
    Number.isFinite(cached) && `${cached} cached`,
    Number.isFinite(usage.completion_tokens) && `${usage.completion_tokens} out`,
  ].filter(Boolean).join(' · ')
}

export function summarizeUsage(steps) {
  const turns = steps.filter(step => step.type === 'llm')
  const reported = turns.filter(step => Number.isFinite(step.usage?.total_tokens))
  if (!reported.length || turns.length === 1) return ''
  // Only show a breakdown when all reported turns include that counter.
  function sum(counter) {
    const counts = reported.map(({ usage }) => counter(usage))
    return counts.every(Number.isFinite) ? counts.reduce((a, b) => a + b, 0) : undefined
  }
  const summary = formatUsage({
    total_tokens: sum(u => u.total_tokens),
    prompt_tokens: sum(u => u.prompt_tokens),
    completion_tokens: sum(u => u.completion_tokens),
    prompt_tokens_details: { cached_tokens: sum(u => u.prompt_tokens_details?.cached_tokens) },
  })
  return reported.length === turns.length ? summary : `${summary} · reported for ${reported.length}/${turns.length} turns`
}
