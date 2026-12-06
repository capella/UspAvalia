// MatrUSP no longer uses a service worker: the browser's HTTP cache is enough,
// and it does not serve an outdated version of the app after a deploy.
//
// This file only exists to remove the service worker that earlier versions
// installed. Browsers that have it fetch this script on their next visit. It
// then:
//
//  1. downloads again every file the old service worker had cached. Those
//     files used to be served without cache headers, so the browser's HTTP
//     cache may keep using its old copies for a while; without this step the
//     page would run a mix of old and new files.
//  2. deletes the old caches and unregisters itself.
//  3. reloads the open pages, which now come from the network.
//
// It can be deleted once old installations are no longer a concern.

self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', e => e.waitUntil((async () => {
  var cacheNames = await self.caches.keys();

  for (var name of cacheNames) {
    var cache = await self.caches.open(name);
    var requests = await cache.keys();
    // cache: 'reload' ignores the HTTP cache and replaces what it has stored
    await Promise.all(requests.map(request =>
      fetch(request.url, {cache: 'reload'}).catch(e => {})
    ));
    await self.caches.delete(name);
  }

  await self.registration.unregister();

  var clients = await self.clients.matchAll({type: 'window'});
  clients.forEach(client => client.navigate(client.url));
})()));
