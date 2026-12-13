import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowRight, ChevronRight, LogOut, Moon, Plus, Sun } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { request, errorText, resourcesPath, type Resource } from './api'
import { ResourcePanel } from './resource-panel'
import './style.css'

const scheme = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')!
const preference = matchMedia('(prefers-color-scheme: dark)')

function ThemeToggle() {
  const [systemDark, setSystemDark] = useState(preference.matches)
  const [theme, setTheme] = useState(scheme.content)
  const dark = theme === 'light dark' ? systemDark : theme === 'dark'
  const label = dark ? '切换浅色主题' : '切换深色主题'

  useEffect(() => {
    const update = () => setSystemDark(preference.matches)
    function sync(event: StorageEvent) {
      if (event.key === 'ov-release-theme' || event.key === null) setTheme(event.newValue ?? 'light dark')
    }
    preference.addEventListener('change', update)
    window.addEventListener('storage', sync)
    return () => {
      preference.removeEventListener('change', update)
      window.removeEventListener('storage', sync)
    }
  }, [])
  useEffect(() => {
    scheme.content = theme
    document.documentElement.dataset.theme = dark ? 'dark' : 'light'
  }, [theme, dark])

  return <Button variant="ghost" size="icon" aria-label={label} title={label} onClick={() => {
    const next = dark === systemDark ? (dark ? 'light' : 'dark') : 'light dark'
    setTheme(next)
    try {
      if (next === 'light dark') localStorage.removeItem('ov-release-theme')
      else localStorage.setItem('ov-release-theme', next)
    } catch {}
  }}>{dark ? <Sun /> : <Moon />}</Button>
}

function App() {
  const [resources, setResources] = useState<Resource[] | null>()
  const [slug, setSlug] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [apiOpen, setApiOpen] = useState(false)
  const current = resources?.find(item => item.slug === slug)

  function reset() {
    setResources(null)
    setApiOpen(false)
    setSlug('')
    setError('')
  }

  async function load() {
    const items = await request<Resource[]>(resourcesPath)
    setResources(items)
    setSlug(items[0]?.slug ?? '')
  }

  useEffect(() => {
    window.addEventListener('session-ended', reset)
    load().catch(reason => {
      setResources(null)
      setError(errorText(reason))
    })
    return () => window.removeEventListener('session-ended', reset)
  }, [])

  async function run(action: () => Promise<void>) {
    setBusy(true)
    setError('')
    try { await action() } catch (reason) { setError(errorText(reason)) } finally { setBusy(false) }
  }

  const alert = error && <p role="alert" className="text-sm text-destructive">{error}</p>
  if (resources === undefined) return <p className="p-8">正在加载资源…</p>
  if (resources === null) return <main className="grid min-h-dvh place-items-center px-5 py-16">
    <Card className="w-full max-w-sm gap-8 p-6 shadow-none sm:p-9">
      <div className="flex items-center justify-between">
        <span className="font-mono text-2xl font-bold tracking-tight">ov-release</span>
        <ThemeToggle />
      </div>
      <h1 className="border-t pt-6 text-lg font-semibold">登录资源管理后台</h1>
      <form className="grid gap-5" onSubmit={event => {
        event.preventDefault()
        const data = Object.fromEntries(new FormData(event.currentTarget))
        run(async () => { await request('/api/auth/login', 'POST', data); await load() })
      }}>
        <label>管理员账号<Input name="username" autoComplete="username" defaultValue="admin" required /></label>
        <label>密码<Input name="password" type="password" autoComplete="current-password" required /></label>
        {error !== '请登录管理员账号' && alert}
        <Button className="mt-2 h-10" disabled={busy}>{busy ? '正在登录…' : '登录'}<ArrowRight /></Button>
      </form>
    </Card>
  </main>

  function select(value: string) {
    setSlug(value)
    setApiOpen(false)
    setError('')
  }

  return <>
    <header className="shell">
      <div className="grid grid-cols-[1fr_auto] items-center gap-y-1 border-b pt-2 sm:grid-cols-[1fr_auto_1fr] sm:pt-0">
        <span className="font-mono text-lg font-bold tracking-tight">ov-release</span>
        <nav aria-label="主导航" className="col-span-2 row-start-2 flex justify-center gap-6 text-sm sm:col-span-1 sm:col-start-2 sm:row-start-1">
          {['资源管理', 'API 说明'].map((title, index) => <button key={title} aria-current={apiOpen === Boolean(index)}
            className="border-b-2 border-transparent py-3 text-muted-foreground hover:text-foreground aria-[current=true]:border-current aria-[current=true]:font-medium aria-[current=true]:text-foreground sm:py-4"
            onClick={() => setApiOpen(Boolean(index))}>{title}</button>)}
        </nav>
        <div className="flex items-center justify-self-end gap-2">
          <ThemeToggle />
          <Button variant="ghost" size="icon" title="退出登录" aria-label="退出登录" disabled={busy} onClick={() => run(async () => {
            await request('/api/auth/logout', 'POST'); reset()
          })}><LogOut /></Button>
        </div>
      </div>
    </header>
    <div className="shell grid gap-4 py-4 split:grid-cols-[24%_minmax(0,1fr)] split:gap-6 split:py-6 lg:gap-8 lg:py-7">
      <aside className="flex min-w-0 items-center gap-2 split:block split:border-e split:pe-3 md:pe-4">
        <h2 className="eyebrow mb-3 hidden px-3 split:block">资源列表　{String(resources.length).padStart(2, '0')}</h2>
        <select className="h-10 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-sm split:hidden" aria-label="选择资源"
          value={slug} disabled={busy || !resources.length} onChange={event => select(event.target.value)}>
          {!slug && <option value="" disabled>选择资源</option>}
          {resources.map(item => <option key={item.slug} value={item.slug}>{item.name} · {item.slug}</option>)}
        </select>
        <nav aria-label="选择资源" className="hidden gap-1 split:grid split:grid-cols-1">
          {resources.map(item => <button key={item.slug} disabled={busy} aria-current={slug === item.slug} title={`${item.name} · ${item.slug}`}
            className="flex items-center justify-between gap-2 rounded-md px-3 py-2 text-start text-sm hover:bg-accent aria-[current=true]:bg-accent"
            onClick={() => select(item.slug)}>
            <span className="min-w-0 truncate font-medium">{item.name}<small className="mt-0.5 block truncate font-mono text-xs text-muted-foreground">{item.slug}</small></span>
            {slug === item.slug && <ChevronRight size={15} className="shrink-0" />}
          </button>)}
        </nav>
        <Button className="h-10 text-muted-foreground split:mt-1 split:w-full split:justify-start" variant="ghost" disabled={busy} onClick={() => select('')}><Plus />新建资源</Button>
      </aside>
      <main className="min-w-0">
        {alert}
        <div hidden={apiOpen}>
        {current ? <ResourcePanel key={slug} resource={current} onTokenChange={enabled => {
          setResources(items => items?.map(item => item.slug === slug ? { ...item, has_token: enabled } : item) ?? null)
        }} /> : <section className="max-w-lg space-y-4">
          <h1 className="text-2xl font-semibold">新建资源</h1>
          <form className="grid gap-3" onSubmit={event => {
            event.preventDefault()
            const data = Object.fromEntries(new FormData(event.currentTarget))
            run(async () => {
              const created = await request<Resource>(resourcesPath, 'POST', data)
              setResources([...resources, created]); select(created.slug)
            })
          }}>
            <label>资源名称<Input name="name" maxLength={100} placeholder="例如 城市数据集" required /></label>
            <label>资源标识<Input name="slug" pattern="[a-z0-9][a-z0-9\-]{0,63}" placeholder="city-data" required />
              <span className="text-xs font-normal text-muted-foreground">用于接口路径，限 1 至 64 位小写字母、数字和连字符，首位不能是连字符。</span>
            </label>
            <Button disabled={busy}>创建资源</Button>
          </form>
        </section>}
        </div>
        {apiOpen && <ApiGuide slug={slug || 'city-data'} />}
      </main>
    </div>
  </>
}

function ApiGuide({ slug }: { slug: string }) {
  return <section className="space-y-4 wrap-anywhere">
    <h1 className="text-2xl font-semibold">客户端 API</h1>
    <p className="text-sm text-muted-foreground">以下接口可公开读取。版本和变体分别进行 URL 编码。省略 ?variant=windows-x64 时只查询 default。</p>
    <dl className="divide-y border-y text-sm">
      {Object.entries({ latest: '最新清单', 'versions/{version}': '指定版本清单', 'download/{version}': '下载跳转 · 301', 'blockmap/{version}': '分块清单跳转 · 301' }).map(([path, name]) =>
        <div key={path} className="grid gap-1 py-3"><dt>{name}</dt><dd><code>GET /r/{slug}/{path}?variant=windows-x64</code></dd></div>)}
    </dl>
    <p className="text-sm leading-6 text-muted-foreground">每个变体独立取未撤回的最大序号。清单包含版本、变体、发布时间和下载信息。请直接使用清单中的相对路径。资源、版本或变体不可用时返回 404。分块清单未配置时也会返回 404，可改用同一变体、同一版本的完整下载。</p>
  </section>
}

createRoot(document.getElementById('root')!).render(<App />)
