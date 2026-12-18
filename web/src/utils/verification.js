import { extractLineNumber } from './common.js'

export function verificationMessage(data) {
  if (data?.error) return data.error
  if (!Array.isArray(data?.errors) || !data.errors.length) return 'Verification failed'
  return data.errors.map(issue => {
    const position = issue.line > 0
      ? `Line ${issue.line}${issue.column ? ', column ' + issue.column : ''}`
      : ''
    return [position, issue.path, issue.field, issue.message,
      issue.detail !== issue.message && issue.detail].filter(Boolean).join(': ')
  }).join('\n')
}

export function verificationLines(data) {
  const locations = Array.isArray(data?.errors) ? data.errors.map(e => e.line) : []
  if (!locations.length) {
    for (const text of (data?.error || '').split('\n')) locations.push(extractLineNumber(text))
  }
  return [...new Set(locations.filter(n => Number.isInteger(n) && n > 0))]
}

export function changeVerification(data) {
  return data?.valid === true
    ? { verifyStatus: 'success', verifyError: null, errorLines: [] }
    : { verifyStatus: 'error', verifyError: verificationMessage(data), errorLines: verificationLines(data) }
}
