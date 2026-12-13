export type Resource = { slug: string; name: string; has_token: boolean }
export type Release = {
  version: string
  variant: string
  sequence: number
  download_url: string
  size?: number
  sha256?: string
  blockmap_url?: string
  published_at: string
  revoked_at?: string
  version_revoked_at?: string
}

export const resourcesPath = '/api/admin/resources'

export async function request<Result>(path: string, method = 'GET', data?: object): Promise<Result> {
  const response = await fetch(path, {
    method,
    headers: data ? { 'Content-Type': 'application/json' } : {},
    body: JSON.stringify(data),
  })
  if (response.status === 204) return undefined as Result
  const result = await response.json()
  if (!response.ok) {
    if (response.status === 401 && path.startsWith(resourcesPath)) {
      window.dispatchEvent(new Event('session-ended'))
    }
    throw new Error(result.error || '请求失败，请重试')
  }
  return result
}

export function errorText(error: unknown) {
  return error instanceof Error && !(error instanceof TypeError) ? error.message : '连接失败，请检查服务后重试'
}
