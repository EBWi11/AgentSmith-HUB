import { onScopeDispose, shallowRef } from 'vue'

export function useConfirmation() {
  const confirmation = shallowRef(null)
  let resolveConfirmation

  function confirmAction(options) {
    if (resolveConfirmation) return Promise.resolve(false)
    return new Promise(resolve => {
      resolveConfirmation = resolve
      confirmation.value = options
    })
  }

  function finishConfirmation(confirmed) {
    const resolve = resolveConfirmation
    resolveConfirmation = undefined
    confirmation.value = null
    resolve?.(confirmed)
  }

  onScopeDispose(() => finishConfirmation(false))

  return { confirmation, confirmAction, finishConfirmation }
}
