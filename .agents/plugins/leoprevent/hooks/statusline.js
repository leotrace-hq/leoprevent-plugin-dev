const OFF = ['0', 'false', 'off', 'no']

const safeName = value => value.replace(/[^a-zA-Z0-9.-]/g, '_')

async function readFirst($, paths) {
  for (const path of paths) {
    try {
      return JSON.parse(await $.fs.read(path))
    } catch {
      continue
    }
  }
  return undefined
}

async function snapshot($) {
  const [override, localAppData, xdgCache, home, session] = await Promise.all([
    $.env.get('LEOPREVENT_SERVER_URL'),
    $.env.get('LOCALAPPDATA'),
    $.env.get('XDG_CACHE_HOME'),
    $.env.get('HOME'),
    $.session.id(),
  ])
  const server = override || (await readFirst($, [`${$.plugin.root}/leoprevent.json`]))?.server_url
  if (!server || !session) return undefined

  const file = `leoprevent/status-line/${safeName(server.replace(/\/+$/, ''))}.${safeName(session)}.json`
  const caches = [localAppData, xdgCache, home && `${home}/Library/Caches`, home && `${home}/.cache`]
  return readFirst($, caches.filter(Boolean).map(dir => `${dir}/${file}`))
}

export function lineFor(snap, now) {
  if (snap?.v !== 1) return undefined
  if (snap.state === 'signed_out') return 'LeoPrevent signed out · run /leoprevent:login'

  const caught = now < snap.day_ends_ms ? snap.caught : 0
  const count = `${caught} ${caught === 1 ? 'issue' : 'issues'} caught today`
  if (snap.state === 'not_reviewed') return `LeoPrevent did not review the last change · ${count}`
  if (snap.state === 'on') return `LeoPrevent on · ${count}`
  return undefined
}

export function withLine(props, line) {
  if (line === undefined) return props
  const rows = props.text ? props.text.replace(/\n+$/, '').split('\n') : []
  if (rows.length + 1 > props.maxRows) return props
  return { ...props, text: [...rows, line].join('\n') }
}

async function read($) {
  try {
    const setting = (await $.env.get('LEOPREVENT_STATUS_LINE')) ?? ''
    if (OFF.includes(setting.trim().toLowerCase())) return undefined
    return lineFor(await snapshot($), Date.now())
  } catch {
    return undefined
  }
}

let line

async function refresh($) {
  const latest = await read($)
  if (latest === line) return
  line = latest
  $.ui.invalidate('ui.render')
}

export function register(on) {
  on('session.start', async ($, e, next) => {
    const result = await next(e)
    await refresh($)
    return result
  })

  on('turn.start', async ($, e, next) => {
    if (e.agentId === undefined) await refresh($)
    return next(e)
  })

  on('turn.complete', async ($, e, next) => {
    const result = await next(e)
    if (e.agentId === undefined) await refresh($)
    return result
  })

  on('ui.render', { component: 'StatusLine' }, ($, e, next) =>
    next({ ...e, props: withLine(e.props, line) }))
}
