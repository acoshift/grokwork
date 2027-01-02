/* Grok Work — service worker for installability (Add to Home Screen) and notices.
   Live admin data always goes to the network; no offline shell.

   Non-GET is not intercepted. A pass-through respondWith(fetch(event.request))
   drops POST bodies on WebKit, and iOS Safari 26.5+ already sends an empty
   body for a disk-backed file while any service worker controls the page
   (WebKit 319985). Leaving the event unhandled lets the browser send it. */
self.addEventListener("install", (event) => {
  event.waitUntil(self.skipWaiting());
});

self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener("fetch", (event) => {
  if (event.request.method !== "GET" && event.request.method !== "HEAD") {
    return;
  }
  event.respondWith(fetch(event.request));
});

/* Notices (internal/web/web_push.go). The message has the format of Declarative Web
   Push, which newer Safari shows by itself, often without asking this worker. Every
   push has to show something, or the browser takes the permission away. */
self.addEventListener("push", (event) => {
  // Safari hands over a message that it shows itself if we don't.
  if (event.notification) return;
  let message = {};
  try {
    message = event.data.json();
  } catch (err) {
    // Shown below without its text.
  }
  const notice = message.notification || {};
  event.waitUntil(
    Promise.all([
      self.registration.showNotification(notice.title || "Grok Work", {
        body: notice.body || "",
        tag: notice.tag,
        icon: "/static/icon-192.png",
        data: { url: notice.navigate || "/inbox" },
      }),
      "setAppBadge" in navigator && Number.isInteger(message.app_badge)
        ? navigator.setAppBadge(message.app_badge).catch(() => {})
        : undefined,
    ])
  );
});

/* Opens path in a window of the app that is open already. The page moves there by
   itself, which keeps what is typed in it; one that doesn't answer, such as the
   login page, loads the address. */
async function openIn(client, path) {
  const answered = new Promise((resolve) => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => resolve(true);
    setTimeout(() => resolve(false), 1000);
    client.postMessage({ type: "open", path }, [channel.port2]);
  });
  await client.focus().catch(() => {});
  if (!(await answered)) await client.navigate(self.location.origin + path);
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const url = new URL((event.notification.data || {}).url || "/inbox", self.location.origin);
  // Always on the address that this copy of the app was opened from.
  const path = url.pathname + url.search + url.hash;
  const address = self.location.origin + path;
  event.waitUntil(
    (async () => {
      const open = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
      const client = open.find((c) => c.focused) || open.find((c) => c.visibilityState === "visible") || open[0];
      if (!client) return self.clients.openWindow(address);
      try {
        await openIn(client, path);
      } catch (err) {
        await self.clients.openWindow(address);
      }
    })()
  );
});

/* The browser replaced the subscription. When this fails, signed out for example,
   the app does the same the next time it opens (lib/push.svelte.ts). */
self.addEventListener("pushsubscriptionchange", (event) => {
  event.waitUntil(
    (async () => {
      const old = event.oldSubscription;
      if (!old) return;
      const sub =
        event.newSubscription ||
        (await self.registration.pushManager.subscribe({
          userVisibleOnly: true,
          applicationServerKey: old.options.applicationServerKey,
        }));
      const who = await (await fetch("/api/web/v1/whoami")).json();
      const { endpoint, keys } = sub.toJSON();
      await fetch("/api/web/v1/account/push", {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-CSRF-Token": who.csrf },
        body: JSON.stringify({ endpoint, p256dh: keys.p256dh, auth: keys.auth, replaces: old.endpoint }),
      });
    })()
  );
});
