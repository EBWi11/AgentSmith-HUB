export function downloadLogCSV(filename, headers, rows) {
  const field = value => {
    let text = typeof value === 'object' && value !== null ? JSON.stringify(value) : String(value ?? '')
    if (typeof value !== 'number' && /^\s*[=+\-@]|^[\t\r\n]/.test(text)) text = "'" + text
    return '"' + text.replaceAll('"', '""') + '"'
  }
  const csv = [headers, ...rows].map(row => row.map(field).join(',')).join('\r\n')
  const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8;' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename + '-' + new Date().toISOString().slice(0, 10) + '.csv'
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
