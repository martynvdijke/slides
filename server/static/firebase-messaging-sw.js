/* Firebase Cloud Messaging service worker (served by the Slides server). */
importScripts('https://www.gstatic.com/firebasejs/13.4.0/firebase-app-compat.js')
importScripts('https://www.gstatic.com/firebasejs/13.4.0/firebase-messaging-compat.js')

const firebaseConfig = __FIREBASE_CONFIG__

firebase.initializeApp(firebaseConfig)

const messaging = firebase.messaging()

messaging.onBackgroundMessage((payload) => {
  const notification = payload.notification || {}
  const data = payload.data || {}
  const title = notification.title || 'Slides'
  self.registration.showNotification(title, {
    body: notification.body || '',
    icon: notification.icon || '/logo.svg',
    badge: '/logo.svg',
    data: { ...data, url: data.url || '/admin' },
    tag: data.type || 'slides',
    renotify: true,
  })
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  const target = (event.notification.data && event.notification.data.url) || '/admin'
  event.waitUntil(
    clients.matchAll({ type: 'window', includeUncontrolled: true }).then((windows) => {
      for (const client of windows) {
        if ('focus' in client) {
          client.navigate(target)
          return client.focus()
        }
      }
      if (clients.openWindow) return clients.openWindow(target)
      return undefined
    }),
  )
})
