import test from 'node:test'
import assert from 'node:assert/strict'
import { upgradeTargets, versionLabel } from '../src/utils/upgrade.js'

const leader = { id: 'L', version: 'v1.2.0', leader: true }
const follower = { id: 'F', version: 'v1.1.0', leader: false }
const state = { self: leader, latest: 'v1.3.0', available: true, nodes: [follower, leader] }

test('Version check distinguishes current, unavailable and active upgrades', () => {
  assert.equal(versionLabel(state), 'New version v1.3.0')
  assert.match(versionLabel({ ...state, latest: leader.version, available: false }), /Up to date/)
  assert.match(versionLabel({ ...state, latest: '' }), /Check failed/)
  assert.match(versionLabel({ ...state, latest: leader.version }), /Cluster update/)
  const progress = { ...state, job: { target: state.latest, status: 'running' } }
  assert.match(versionLabel(progress), /Upgrading/)
  assert.deepEqual(upgradeTargets(progress, 'cluster'), [])
})

test('Only the leader submits changes and only for the displayed, outdated nodes', () => {
  assert.deepEqual(upgradeTargets(state, 'leader'), [leader])
  assert.deepEqual(upgradeTargets(state, 'cluster'), [follower, leader])
  assert.deepEqual(upgradeTargets({ ...state, latest: leader.version }, 'cluster'), [follower])
  assert.deepEqual(upgradeTargets({ ...state, self: follower }, 'cluster'), [])
})
