import { useEffect, useState } from 'react'
import { ArrowUpRight, Check, ChevronDown, ChevronRight, Copy, KeyRound, Plus, RefreshCw, Upload, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { request, errorText, resourcesPath, type Release, type Resource } from './api'

type Props = { resource: Resource; onTokenChange: (enabled: boolean) => void }

function variantQuery(variant: string) {
  return variant === 'default' ? '' : `?variant=${encodeURIComponent(variant)}`
}

function ManifestLink({ path, available }: { path: string; available: boolean }) {
  const [feedback, setFeedback] = useState('')
  const address = new URL(path, location.origin).href
  useEffect(() => {
    if (!feedback) return
    const timeout = window.setTimeout(() => setFeedback(''), 2500)
    return () => clearTimeout(timeout)
  }, [feedback])

  async function copy() {
    try {
      await navigator.clipboard.writeText(address)
      setFeedback('已复制')
    } catch {
      setFeedback('请手动复制')
    }
  }

  return <div className="mt-3 flex items-center gap-2 rounded-lg border py-1 ps-3 pe-1 text-sm">
    <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">最新清单</span>
    <div className="min-w-0 flex-1 font-mono wrap-anywhere">
      {feedback === '请手动复制' ? <code className="select-all">{address}</code> : available ?
        <a aria-label={`打开最新清单 ${path}`} className="hover:underline underline-offset-4" href={path} target="_blank" rel="noreferrer">{path}</a> : path}
    </div>
    <Button variant="ghost" size="sm" aria-label="复制最新清单地址" title="复制完整地址" onClick={copy}>
      {feedback === '已复制' ? <Check /> : <Copy />}<span role="status">{feedback || '复制'}</span>
    </Button>
  </div>
}

function ReleaseRow({ items, client, latest, busy, onRevoke, onAdd }: {
  items: Release[]; client: string; latest: Map<string, Release>; busy: boolean
  onRevoke: (variant?: string) => void; onAdd: () => void
}) {
  const [expanded, setExpanded] = useState(false)
  const { version, sequence, version_revoked_at } = items[0]
  const active = items.filter(item => !item.revoked_at).length
  const current = items.filter(item => latest.get(item.variant) === item).length
  return <li className="border-b">
      <button className="group flex w-full items-center gap-2 py-3 text-start sm:gap-3" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <ChevronRight size={15} className="shrink-0 text-muted-foreground group-aria-expanded:rotate-90" />
        <span className="min-w-0 flex-1">
          <code className="text-sm font-semibold wrap-anywhere">{version}</code>
          <span className="ms-2 font-mono text-xs text-muted-foreground">#{sequence}</span>
        </span>
        <span className="text-xs text-muted-foreground">{items.length} 个变体</span>
        <span className="rounded-md bg-accent px-2 py-1 text-xs font-medium">
          {version_revoked_at ? '整版已撤回' : current ? `${current} 个最新` : `${active} 个可用`}
        </span>
      </button>
    {expanded && <div className="divide-y pb-2 text-sm wrap-anywhere sm:ps-7">
      <div className="flex items-center justify-between pb-2">
        {version_revoked_at ? <span className="text-xs text-muted-foreground">整版撤回于 {new Date(version_revoked_at).toLocaleString('zh-CN')}</span> : <>
          <Button size="sm" variant="outline" disabled={busy} onClick={onAdd}><Plus />添加变体</Button>
          <Button size="sm" variant="ghost" disabled={busy} className="text-destructive" onClick={() => onRevoke()}>撤回整版</Button>
        </>}
      </div>
      {items.map(item => <VariantDetails key={item.variant} item={item} client={client} latest={latest.get(item.variant) === item}
        busy={busy} onRevoke={() => onRevoke(item.variant)} />)}
    </div>}
  </li>
}

function VariantDetails({ item, client, latest, busy, onRevoke }: {
  item: Release; client: string; latest: boolean; busy: boolean; onRevoke: () => void
}) {
  const segment = encodeURIComponent(item.version) + variantQuery(item.variant)
  return <section className="space-y-2 py-3">
      <div className="flex items-center justify-between gap-2">
        <h3 className="min-w-0 font-mono font-semibold">{item.variant}</h3>
        <span className="shrink-0 text-xs text-muted-foreground">{item.revoked_at ? '已撤回' : latest ? '最新' : '已发布'}</span>
      </div>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 text-xs [&_dt]:text-muted-foreground [&_dd]:font-mono">
        <dt>发布时间</dt><dd>{new Date(item.published_at).toLocaleString('zh-CN')}</dd>
        {item.revoked_at && <><dt>撤回时间</dt><dd>{new Date(item.revoked_at).toLocaleString('zh-CN')}</dd></>}
        <dt>下载地址</dt><dd>{item.download_url}</dd>
        {item.size !== undefined && <><dt>下载大小</dt><dd>{item.size} 字节</dd></>}
        {item.sha256 && <><dt>SHA-256</dt><dd>{item.sha256}</dd></>}
        {item.blockmap_url && <><dt>分块清单</dt><dd>{item.blockmap_url}</dd></>}
      </dl>
      {!item.revoked_at && <div className="flex flex-wrap items-center gap-x-4">
        <a className="text-link" href={`${client}/versions/${segment}`} target="_blank" rel="noreferrer">清单<ArrowUpRight size={14} /></a>
        <a className="text-link" href={`${client}/download/${segment}`} target="_blank" rel="noreferrer">版本下载<ArrowUpRight size={14} /></a>
        {item.blockmap_url && <a className="text-link" href={`${client}/blockmap/${segment}`} target="_blank" rel="noreferrer">分块清单<ArrowUpRight size={14} /></a>}
        <Button disabled={busy} size="sm" variant="ghost" className="ms-auto text-destructive" onClick={onRevoke}>撤回变体</Button>
      </div>}
  </section>
}

export function ResourcePanel({ resource, onTokenChange }: Props) {
  const [history, setHistory] = useState<Release[]>([])
  const [busy, setBusy] = useState(true)
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [publishing, setPublishing] = useState<Release | 'new' | null>(null)
  const target = publishing === 'new' ? null : publishing
  const [selection, setSelection] = useState('')
  const root = `${resourcesPath}/${resource.slug}`
  const client = `/r/${encodeURIComponent(resource.slug)}`
  const versions = new Map<string, Release[]>()
  const latest = new Map<string, Release>()
  for (const item of history) {
    if (!versions.has(item.version)) versions.set(item.version, [])
    versions.get(item.version)!.push(item)
    if (!item.revoked_at && !latest.has(item.variant)) latest.set(item.variant, item)
  }
  const selected = selection || (latest.has('default') ? 'default' : latest.keys().next().value ?? 'default')
  const variants = new Set(['default', ...history.map(item => item.variant)])

  async function run(action: () => Promise<void>) {
    setBusy(true)
    setError('')
    setMessage('')
    try { await action() } catch (reason) { setError(errorText(reason)) } finally { setBusy(false) }
  }

  async function refresh() {
    setHistory(await request<Release[]>(`${root}/releases`))
  }

  useEffect(() => { run(refresh) }, [root])

  function changeToken(enable: boolean) {
    if (resource.has_token && !confirm(`${enable ? '轮换' : '停用'}后，${resource.name} 的原令牌立即失效。确认继续？`)) return
    run(async () => {
      setToken('')
      const result = await request<{token: string}>(`${root}/token`, enable ? 'POST' : 'DELETE')
      setToken(result.token)
      onTokenChange(enable)
    })
  }

  function revoke(version: string, variant?: string) {
    const label = `${version} · ${variant || '整版（含所有变体，无法再添加）'}`
    if (!confirm(`撤回 ${resource.name} 的 ${label} 后将永久停止相应跳转。确认撤回？`)) return
    run(async () => {
      const suffix = variant ? `/variants/${encodeURIComponent(variant)}` : ''
      await request(`${root}/releases/${encodeURIComponent(version)}${suffix}/revoke`, 'POST')
      await refresh()
      setMessage(`已撤回 ${label}`)
    })
  }

  return <>
    <div className="flex items-center justify-between gap-4">
      <div className="min-w-0 wrap-anywhere">
        <h1 className="font-mono text-2xl font-bold tracking-tight sm:text-3xl">{resource.slug}</h1>
        <p className="mt-0.5 text-sm text-muted-foreground">{resource.name}</p>
      </div>
      <Button variant={publishing ? 'outline' : 'default'} disabled={busy} aria-expanded={!!publishing} onClick={() => {
        setPublishing(publishing ? null : 'new')
        setMessage('')
        setError('')
      }}>{publishing ? <><X />取消发布</> : <><Plus />发布新版</>}</Button>
    </div>
    {variants.size > 1 && <label className="mt-3 flex items-center text-xs text-muted-foreground">清单变体
      <select className="h-8 min-w-0 rounded-md border bg-background px-2 font-mono text-foreground" value={selected} onChange={event => setSelection(event.target.value)}>
        {Array.from(variants, variant => <option key={variant} value={variant}>{variant}</option>)}
      </select>
    </label>}
    <ManifestLink key={selected} path={`${client}/latest${variantQuery(selected)}`} available={latest.has(selected)} />
    {!busy && !latest.has(selected) && !error && <p className="mt-2 text-xs text-muted-foreground">该变体暂无可用版本。</p>}
    {error && <p role="alert" className="notice text-destructive">{error}</p>}
    {message && <p role="status" className="notice">{message}</p>}
    {publishing && <section className="mt-4 rounded-lg border p-3 sm:p-4">
      <form key={target?.version} className="grid gap-3" onSubmit={event => {
        event.preventDefault()
        const form = event.currentTarget
        const data = Object.fromEntries(new FormData(form))
        run(async () => {
          const result = await request<Release>(`${root}/releases`, 'POST', {
            ...data, sequence: Number(data.sequence),
            size: data.size === '' ? undefined : Number(data.size),
            sha256: data.sha256 || undefined,
          })
          setPublishing(null)
          setSelection(result.variant)
          setMessage(`已确认发布 ${result.version} · ${result.variant}`)
          await refresh()
        })
      }}>
        <div className="grid gap-3 sm:grid-cols-3">
          <label>版本标识<Input autoFocus={!target} readOnly={!!target} defaultValue={target?.version} disabled={busy} name="version" maxLength={128} placeholder="例如 v1.0.0" required /></label>
          <label>发布序号<Input disabled={busy} readOnly={!!target} name="sequence" defaultValue={target?.sequence ?? (history[0]?.sequence ?? 0) + 1} type="number" min={1} max={Number.MAX_SAFE_INTEGER} required /></label>
          <label>变体标识<Input autoFocus={!!target} disabled={busy} name="variant" defaultValue={target ? '' : 'default'} pattern="[A-Za-z0-9][A-Za-z0-9._+\-]{0,63}" maxLength={64} placeholder="windows-x64" required /></label>
        </div>
        <label>HTTPS 下载地址<Input disabled={busy} name="download_url" type="url" maxLength={4096} placeholder="https://example.org/file.zip" required /></label>
        <div className="grid gap-3 sm:grid-cols-2">
          <label>下载大小（字节，可选）<Input disabled={busy} name="size" type="number" min={0} max={Number.MAX_SAFE_INTEGER} step={1} placeholder="例如 1024" /></label>
          <label>SHA-256（可选）<Input disabled={busy} name="sha256" pattern="[0-9a-fA-F]{64}" placeholder="64 位十六进制摘要" /></label>
        </div>
        <label>分块清单地址（可选）<Input disabled={busy} name="blockmap_url" type="url" maxLength={4096} placeholder="由发布方托管的 HTTPS 清单地址" /></label>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-xs text-muted-foreground">同版共用序号，每个变体分别取最大有效序号。</p>
          <Button disabled={busy}><Upload />{target ? '发布变体' : '发布版本'}</Button>
        </div>
      </form>
    </section>}
    <section className="mt-4" aria-busy={busy}>
      <div className="flex items-center justify-between border-b pb-1">
        <h2 className="text-sm font-medium">版本历史 <span className="eyebrow ms-2">/ {versions.size}</span></h2>
        <Button variant="ghost" size="icon" className="text-muted-foreground" aria-label="刷新历史" title="刷新历史" disabled={busy} onClick={() => run(refresh)}><RefreshCw /></Button>
      </div>
      {!history.length ? <p className="border-b py-6 text-center text-sm text-muted-foreground">{busy ? '读取中…' : '暂无发布记录'}</p> :
        <ul>{Array.from(versions, ([version, items]) => <ReleaseRow key={version} items={items} client={client} latest={latest} busy={busy || !!publishing}
          onRevoke={variant => revoke(version, variant)} onAdd={() => { setError(''); setMessage(''); setPublishing(items[0]) }} />)}</ul>}
    </section>
    <details className="group mt-3 space-y-3" onToggle={event => { if (!event.currentTarget.open && !busy) setToken('') }}>
      <summary className="flex cursor-pointer list-none items-center gap-2 py-2 text-sm font-medium"><KeyRound size={16} />自动发布令牌
        <span className="ms-auto text-xs text-muted-foreground">{resource.has_token ? '已启用' : '未启用'}</span><ChevronDown size={15} className="group-open:rotate-180" />
      </summary>
      <p className="text-sm text-muted-foreground">仅可发布当前资源。将令牌保存到 GitHub Actions 的 OV_RELEASE_TOKEN Secret。</p>
      <div className="flex gap-2">
        <Button disabled={busy} variant="outline" onClick={() => changeToken(true)}>{resource.has_token ? '轮换令牌' : '生成令牌'}</Button>
        {resource.has_token && <Button disabled={busy} variant="ghost" className="text-destructive" onClick={() => changeToken(false)}>停用令牌</Button>}
      </div>
      {token && <div className="space-y-2 rounded-md bg-accent p-3 text-sm">
        <p>仅显示一次，请复制保存。切换资源后将清除。</p>
        <code className="block cursor-text break-all select-all">{token}</code>
        <Button size="sm" variant="outline" onClick={() => setToken('')}>已保存，隐藏</Button>
      </div>}
    </details>
  </>
}
