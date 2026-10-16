import message from './message'

export function apiErrorMessage(result, fallback) {
  if (!result || result.status === 0 || result.code === 4011) return undefined
  return result.msg || fallback
}

export function showApiError(result, fallback) {
  const text = apiErrorMessage(result, fallback)
  if (!text) return false
  message.error(text)
  return true
}

export class ApiResultError extends Error {
  constructor(result, fallback) {
    super(result?.msg || fallback)
    this.name = 'ApiResultError'
    this.result = result
  }
}

export function showRequestError(error, fallback) {
  if (error instanceof ApiResultError) {
    return showApiError(error.result, fallback)
  }
  message.error(error?.message || fallback)
  return true
}
