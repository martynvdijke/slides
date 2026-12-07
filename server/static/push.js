/* Browser push notifications for the Slides admin console. */
import { initializeApp } from 'https://www.gstatic.com/firebasejs/13.4.0/firebase-app.js'
import {
  deleteToken,
  getMessaging,
  getToken,
  isSupported,
  onMessage,
} from 'https://www.gstatic.com/firebasejs/13.4.0/firebase-messaging.js'

const els = {
  state: document.getElementById('push-state'),
  detail: document.getElementById('push-detail'),
  enable: document.getElementById('btn-push-enable'),
  disable: document.getElementById('btn-push-disable'),
  test: document.getElementById('btn-push-test'),
}

if (els.state) {
  let status = null
  let app = null
  let messaging = null
  let registration = null
  let busy = false

  const setDetail = (text) => {
    if (els.detail) els.detail.textContent = text || ''
  }

  const setButtons = () => {
    const registered = !!(status && status.user_token_count > 0)
    if (els.enable) els.enable.classList.toggle('hidden', registered)
    if (els.disable) els.disable.classList.toggle('hidden', !registered)
    if (els.test) els.test.disabled = !registered || !status || !status.configured || busy
    if (els.enable) els.enable.disabled = busy || !status || !status.ready
    if (els.disable) els.disable.disabled = busy
  }

  const render = () => {
    if (!status) {
      if (els.state) els.state.textContent = 'Sign in to configure'
      return
    }
    const registered = status.user_token_count > 0
    if (els.state) els.state.textContent = registered ? 'Registered' : 'Not registered'
    setButtons()
    if (!status.enabled) setDetail(status.error || 'Push notifications are disabled.')
    else if (!status.configured) setDetail(status.error || 'The server cannot send push notifications.')
    else if (!status.ready) setDetail(status.error || 'The Firebase web config is incomplete.')
    else setDetail(`${status.token_count} device(s) registered for this account.`)
  }

  async function loadStatus() {
    try {
      const res = await fetch('/api/admin/push/status', { credentials: 'same-origin' })
      if (res.status === 401) { status = null; render(); return null }
      if (!res.ok) throw new Error('HTTP ' + res.status)
      status = await res.json()
      render()
      return status
    } catch (err) {
      if (els.state) els.state.textContent = 'Unavailable'
      setDetail('Could not read push status: ' + (err.message || err))
      return null
    }
  }

  function ensureMessaging() {
    if (messaging) return messaging
    app = initializeApp(status.web_config)
    messaging = getMessaging(app)
    onMessage(messaging, (payload) => {
      const n = payload.notification || {}
      if ('Notification' in window && Notification.permission === 'granted') {
        new Notification(n.title || 'Slides', { body: n.body || '', icon: '/logo.svg' })
      }
    })
    return messaging
  }

  async function enable() {
    if (!status) await loadStatus()
    if (!status || !status.ready) { render(); return }
    busy = true; setButtons(); setDetail('Requesting permission…')
    try {
      if (!(await isSupported())) throw new Error('This browser does not support web push.')
      const permission = await Notification.requestPermission()
      if (permission !== 'granted') throw new Error('Notification permission was not granted.')
      registration = await navigator.serviceWorker.register('/firebase-messaging-sw.js', { scope: '/' })
      await navigator.serviceWorker.ready
      const token = await getToken(ensureMessaging(), {
        vapidKey: status.vapid_public_key,
        serviceWorkerRegistration: registration,
      })
      if (!token) throw new Error('Firebase did not return a registration token.')
      const res = await fetch('/api/admin/push/register', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token, user_agent: navigator.userAgent }),
      })
      if (!res.ok) throw new Error('The server rejected the registration.')
      await loadStatus()
      setDetail('This browser is registered for push notifications.')
    } catch (err) {
      setDetail(err.message || 'Could not enable push notifications.')
    } finally {
      busy = false; setButtons()
    }
  }

  async function disable() {
    busy = true; setButtons(); setDetail('Removing this browser…')
    try {
      if (status && status.ready) {
        const token = await getToken(ensureMessaging(), { vapidKey: status.vapid_public_key }).catch(() => '')
        if (token) {
          await fetch('/api/admin/push/unregister', {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ token }),
          })
        }
        await deleteToken(ensureMessaging()).catch(() => false)
      }
      await loadStatus()
      setDetail('This browser is no longer registered.')
    } catch (err) {
      setDetail(err.message || 'Could not disable push notifications.')
    } finally {
      busy = false; setButtons()
    }
  }

  async function sendTest() {
    busy = true; setButtons(); setDetail('Sending test notification…')
    try {
      const res = await fetch('/api/admin/push/test', { method: 'POST', credentials: 'same-origin' })
      const body = await res.json().catch(() => ({}))
      if (!res.ok) throw new Error(body.error || 'Test failed')
      setDetail(`Test accepted by Firebase for ${body.sent || 0} device(s).`)
    } catch (err) {
      setDetail(err.message || 'Could not send the test notification.')
    } finally {
      busy = false; setButtons()
    }
  }

  els.enable?.addEventListener('click', enable)
  els.disable?.addEventListener('click', disable)
  els.test?.addEventListener('click', sendTest)

  // Load when the admin opens Settings, and once at startup in case the
  // session already exists.
  document.querySelector('[data-view="settings"]')?.addEventListener('click', loadStatus)
  loadStatus()
}
