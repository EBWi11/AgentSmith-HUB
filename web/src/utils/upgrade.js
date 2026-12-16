// Each segment has its own unit. Redis acknowledges verification and the
// coordinator advances the node index only after restart and configuration sync.
export function upgradeProgress(state) {
  const { job, progress } = state ?? {}
  const count = job?.nodes?.length
  if (!count || !['running', 'success'].includes(job.status)) return null
  const done = job.status === 'success'
  const restarting = done || job.index >= 0
  const ready = done ? count : Math.max(0, job.index)
  const verified = restarting ? count : progress?.verified ?? 0
  const downloaded = progress?.downloaded ?? 0
  const total = progress?.total ?? 0
  const fraction = verified === count ? 1 : total > 0 ? Math.min(1, downloaded / total) : null
  const downloadLabel = fraction === null
    ? (downloaded ? `${(downloaded / 1048576).toFixed(1)} MiB` : '…')
    : `${Math.floor(fraction * 100)}%`
  const stage = done ? -1 : restarting ? 2 : fraction === 1 ? 1 : 0
  return {
    stage,
    message: progress?.syncing && !done ? 'Waiting for cluster sync' : stage === 0 && progress ? 'Downloading release' : job.message,
    segments: [
      { name: 'Download', value: fraction, label: downloadLabel },
      { name: 'Verify', value: verified / count, label: `${verified}/${count}` },
      { name: 'Restart', value: ready / count, label: `${ready}/${count}` }
    ]
  }
}

export function versionLabel(state) {
  if (!state) return 'Checking version…'
  const { self, job, latest, available } = state
  if (job?.status === 'running') {
    const bar = upgradeProgress(state)
    const step = bar?.segments[bar.stage]
    return step ? `Upgrading · ${step.name} ${step.label}` : `Upgrading to ${job.target}…`
  }
  if (!latest) return `${self.version} · Check failed`
  if (available) return self.version === latest ? `${latest} · Cluster update` : `New version ${latest}`
  return self.version === latest ? `${latest} · Up to date` : `${self.version} · Latest ${latest}`
}

export function upgradeTargets(state, scope) {
  if (!state?.self.leader || !state.available || !state.latest || state.job?.status === 'running') return []
  return state.nodes.filter(n => (scope === 'cluster' || n.leader) && n.version !== state.latest)
}
