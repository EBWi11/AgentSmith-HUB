export function versionLabel(state) {
  if (!state) return 'Checking version…'
  const { self, job, latest, available } = state
  if (job?.status === 'running') return `Upgrading to ${job.target}…`
  if (!latest) return `${self.version} · Check failed`
  if (available) return self.version === latest ? `${latest} · Cluster update` : `New version ${latest}`
  return self.version === latest ? `${latest} · Up to date` : `${self.version} · Latest ${latest}`
}

export function upgradeTargets(state, scope) {
  if (!state?.self.leader || !state.available || !state.latest || state.job?.status === 'running') return []
  return state.nodes.filter(n => (scope === 'cluster' || n.leader) && n.version !== state.latest)
}
