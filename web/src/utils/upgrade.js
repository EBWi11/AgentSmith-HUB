export function upgradePollDelay(state) {
  if (state?.job?.status === 'running') return 2_000
  return state?.pending ? 60_000 : 120_000
}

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

export function isLatestVersion(state, version) {
  return !!state?.latest && !state.pending && !state.error && state.job?.status !== 'running' && version === state.latest
}

export function versionLabel(state) {
  if (!state) return 'Checking version…'
  const { self, job, latest, available } = state
  if (job?.status === 'running') {
    const bar = upgradeProgress(state)
    const step = bar?.segments[bar.stage]
    return step ? `Upgrading · ${step.name} ${step.label}` : `Upgrading to ${job.target}…`
  }
  if (state.pending) return self.version
  if (!latest) return `${self.version} · Check failed`
  if (isLatestVersion(state, self.version)) return available ? `${self.version} · Cluster update` : self.version
  if (available) return `New version ${latest}`
  return `${self.version} · Latest ${latest}`
}

// A rollout always covers every node that is behind the release. There is no
// per-node or leader-only selection.
export function upgradeTargets(state) {
  if (!state?.self.leader || state.pending || !state.available || !state.latest || state.job?.status === 'running') return []
  return state.nodes.filter(node => node.version !== state.latest)
}

export function upgradeComparison(state) {
  const job = state?.job?.status === 'running' ? state.job : null
  if (!job && (!state?.available || state.pending || !state.latest)) return null
  const target = job?.target ?? state.latest
  const nodes = job?.nodes ?? state.nodes
  const versions = [...new Set(nodes.map(node => node.version).filter(v => v && v !== target))].sort()
  if (!versions.length) return null
  return { target, key: [target, ...versions].join('/') }
}
