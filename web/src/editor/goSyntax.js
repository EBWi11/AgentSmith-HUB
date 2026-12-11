// Keep literal and comment ranges out of Go statement completion and indentation.
export function scanGoLine(line, initialState = '') {
  let state = initialState
  let code = ''
  let stringStart = state ? -1 : null
  for (let index = 0; index < line.length; index++) {
    const char = line[index]
    const pair = line.slice(index, index + 2)
    if (state === '/*') {
      if (pair === '*/') {
        state = ''
        index++
        code += '  '
      } else {
        code += ' '
      }
    } else if (state) {
      if (char === state) {
        state = ''
        stringStart = null
      } else if (char === '\\' && state !== '`' && index + 1 < line.length) {
        index++
        code += ' '
      }
      code += ' '
    } else if (pair === '//') {
      return { state: '//', code, stringStart: null }
    } else if (pair === '/*') {
      state = '/*'
      index++
      code += '  '
    } else if (['"', "'", '`'].includes(char)) {
      state = char
      stringStart = index
      code += ' '
    } else {
      code += char
    }
  }
  return { state, code, stringStart }
}

export function scanGoPrefix(lines) {
  let state = ''
  let inImport = false
  let braceDepth = 0
  for (const line of lines.slice(0, -1)) {
    const result = scanGoLine(line, state)
    state = ['`', '/*'].includes(result.state) ? result.state : ''
    if (/^\s*import\s*\(/.test(result.code)) inImport = true
    if (inImport && result.code.includes(')')) inImport = false
    for (const char of result.code) {
      if (char === '{') braceDepth++
      else if (char === '}') braceDepth = Math.max(0, braceDepth - 1)
    }
  }
  const last = scanGoLine(lines.at(-1), state)
  return { ...last, inImport: inImport || /^\s*import\b/.test(last.code), topLevel: braceDepth === 0 }
}
