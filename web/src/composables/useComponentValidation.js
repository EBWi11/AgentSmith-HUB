import { ref, inject } from 'vue'
import { verificationMessage } from '../utils/verification.js'
import { hubApi } from '../api'
import { extractLineNumber, getComponentTypeLabel } from '../utils/common'

/**
 * Component validation composable
 * Centralizes validation logic for different component types
 */
export function useComponentValidation(confirmAction) {
  const validationResult = ref({
    isValid: true,
    errors: [],
    warnings: []
  })
  
  const errorLines = ref([])
  const showValidationPanel = ref(false)
  const verifyLoading = ref(false)
  let validationRequest = 0
  const realtimeValidationWarning = ref('')
  
  // Track dismissed error content to prevent re-showing same errors
  const dismissedErrorHash = ref(null)
  
  // Global message component
  const $message = inject('$message', window?.$toast)
  
  /**
   * Generate hash for error content to compare changes
   */
  const getErrorHash = (errors, warnings) => {
    const content = JSON.stringify({ errors, warnings })
    return content
  }
  
  /**
   * Clear validation state
   */
  const clearValidation = () => {
    validationRequest++
    validationResult.value = { isValid: true, errors: [], warnings: [] }
    errorLines.value = []
    showValidationPanel.value = false
    dismissedErrorHash.value = null
    realtimeValidationWarning.value = ''
  }
  
  /**
   * Dismiss validation panel (called when user clicks X)
   */
  const dismissValidationPanel = () => {
    showValidationPanel.value = false
    // Remember current error content so we don't re-show it
    dismissedErrorHash.value = getErrorHash(validationResult.value.errors, validationResult.value.warnings)
  }
  
  /**
   * Process validation response and update UI state
   */
  const processValidationResponse = (response, componentType, showMessages = false) => {
    realtimeValidationWarning.value = ''
    const data = response?.data || {}
    const warnings = Array.isArray(data.warnings) ? data.warnings : []
    if (data.valid && !warnings.length) {
      clearValidation()
      if (showMessages) {
        const typeLabel = getComponentTypeLabel(componentType)
        $message?.success?.(`${typeLabel} configuration is valid`)
      }
      return true
    }
    
    // Handle validation errors
    let errors = []
    if (Array.isArray(data.errors) && (data.errors.length || data.valid)) {
      // Structured error response
      errors = data.errors
    } else if (data.error) {
      // Single error message  
      const lineNumber = extractLineNumber(data.error, componentType)
      errors = [{
        line: lineNumber !== null ? lineNumber : 'Unknown',
        message: data.error,
        detail: data.detail || null
      }]
    } else {
      // Generic error
      errors = [{
        line: 'Unknown',
        message: 'Validation failed',
        detail: null
      }]
    }
    
    validationResult.value = {
      isValid: data.valid === true,
      errors,
      warnings
    }
    
    errorLines.value = errors.map(err => {
      if (typeof err.line === 'number') {
        return err.line
      }
      const lineNumber = extractLineNumber(err.message, componentType)
      return lineNumber !== null ? lineNumber : null
    }).filter(line => line > 0)
    
    // Only show panel if error content has changed (or user hasn't dismissed it)
    const currentErrorHash = getErrorHash(errors, warnings)
    if (showMessages || (!data.valid && currentErrorHash !== dismissedErrorHash.value)) {
      showValidationPanel.value = true
      dismissedErrorHash.value = null // Clear dismissed state since errors changed
    } else if (data.valid) {
      showValidationPanel.value = false
    }
    
    if (showMessages) {
      const errorCount = errors.length
      const warningCount = warnings.length
      
      if (errorCount > 0) {
        $message?.error?.(`Verification failed: ${errorCount} error${errorCount > 1 ? 's' : ''} found`)
      } else if (warningCount > 0) {
        $message?.warning?.(`Verification completed with ${warningCount} warning${warningCount > 1 ? 's' : ''}`)
      }
    }
    
    return data.valid === true
  }
  
  /**
   * Real-time validation (silent, no user messages)
   */
  const validateRealtime = async (componentType, componentId, content) => {
    if (!componentType || !componentId || !content) {
      return true
    }
    
    const request = ++validationRequest
    try {
      const response = await hubApi.verifyComponent(componentType, componentId, content)
      if (request !== validationRequest) return false
      return processValidationResponse(response, componentType, false)
    } catch (error) {
      if (request !== validationRequest) return false
      const hasExistingResult =
        validationResult.value.errors.length > 0 || validationResult.value.warnings.length > 0
      realtimeValidationWarning.value = hasExistingResult
        ? 'Live validation is temporarily unavailable. Showing the last known result.'
        : 'Live validation is temporarily unavailable. Use Verify to refresh validation results.'
      return false
    }
  }
  
  /**
   * Manual verification (with user messages)
   */
  const verifyComponent = async (componentType, componentId, content) => {
    if (!componentType || !componentId) {
      $message?.warning?.('Missing component information')
      return false
    }
    
    if (!content) {
      $message?.warning?.('No content to verify')
      return false
    }
    
    verifyLoading.value = true
    realtimeValidationWarning.value = ''
    
    const request = ++validationRequest
    try {
      const response = await hubApi.verifyComponent(componentType, componentId, content)
      if (request !== validationRequest) return false
      return processValidationResponse(response, componentType, true)
    } catch (error) {
      if (request !== validationRequest) return false
      const data = error.response?.data || { error: error.message || 'Verification request failed' }
      return processValidationResponse({ data }, componentType, true)
    } finally {
      verifyLoading.value = false
    }
  }
  
  /**
   * Pre-save validation with user confirmation
   */
  const validateBeforeSave = async (componentType, componentId, content, isNewComponent = false) => {
    if (!content) {
      return true // Allow saving empty content
    }
    
    const action = isNewComponent ? 'Create anyway' : 'Save anyway'
    let message
    try {
      const response = await hubApi.verifyComponent(componentType, componentId, content)
      if (response.data?.valid === true) return true
      message = verificationMessage(response.data)
    } catch (error) {
      message = error.response?.data?.error || error.message || 'Unknown verification error'
    }
    return confirmAction({
      title: 'Verification failed',
      message,
      confirmLabel: action,
      tone: 'warning'
    })
  }
  
  /**
   * Post-save verification (with messages)
   */
  const verifyAfterSave = async (componentType, componentId, action = 'saved', content = undefined) => {
    try {
      const response = await hubApi.verifyComponent(componentType, componentId, content)
      
      if (response.data && response.data.valid) {
        $message?.success?.(`${action.charAt(0).toUpperCase() + action.slice(1)} and verified successfully`)
      } else {
        const errorMessage = verificationMessage(response.data)
        $message?.warning?.(`${action.charAt(0).toUpperCase() + action.slice(1)} but verification failed: ${errorMessage}`)
        
        // Extract line number for highlighting
        const lineNumber = extractLineNumber(errorMessage, componentType)
        if (lineNumber) {
          errorLines.value = [lineNumber]
        }
      }
    } catch (error) {
      const errorMessage = error.response?.data?.error || error.message || 'Unknown verification error'
      $message?.warning?.(`${action.charAt(0).toUpperCase() + action.slice(1)} but verification failed: ${errorMessage}`)
      
      const lineNumber = extractLineNumber(errorMessage, componentType)
      if (lineNumber) {
        errorLines.value = [lineNumber]
      }
    }
  }
  
  return {
    validationResult,
    errorLines,
    showValidationPanel,
    verifyLoading,
    realtimeValidationWarning,
    clearValidation,
    dismissValidationPanel,
    validateRealtime,
    verifyComponent,
    validateBeforeSave,
    verifyAfterSave
  }
} 