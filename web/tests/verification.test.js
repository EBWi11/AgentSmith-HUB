import test from 'node:test'
import assert from 'node:assert/strict'
import { changeVerification } from '../src/utils/verification.js'

test('structured errors preserve the declaration, cause and all distinct lines', () => {
  const state = changeVerification({ valid: false, errors: [
    { line: 7, column: 3, path: 'rule["abc"] / check', field: 'actor', message: 'Unknown type', detail: 'Expected EQU' },
    { line: 7, message: 'Missing operand' },
    { line: 12, message: 'Bad range', detail: 'Bad range' }
  ] })
  assert.equal(state.verifyStatus, 'error')
  assert.deepEqual(state.errorLines, [7, 12])
  assert.equal(state.verifyError, 'Line 7, column 3: rule["abc"] / check: actor: Unknown type: Expected EQU\nLine 7: Missing operand\nLine 12: Bad range')
})

test('pending change errors survive refresh and valid results clear stale highlights', () => {
  const state = changeVerification({error: 'line 8, column 4: invalid\nline 11: invalid'})
  assert.deepEqual(state.errorLines, [8, 11])
  assert.equal(changeVerification({}).verifyStatus, 'error')
  Object.assign(state, changeVerification({ valid: true, warnings: [{line:1}] }))
  assert.deepEqual(state, {verifyStatus:'success',verifyError:null,errorLines:[]})
})
