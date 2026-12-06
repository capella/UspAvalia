// MatrUSP no longer uses a service worker: the browser's HTTP cache is enough,
// and it does not serve an outdated version of the app after a deploy.
//
// This file only exists to remove the service worker that earlier versions
// installed. Browsers that have it fetch this script on their next visit; it
// then deletes the old caches, unregisters itself and reloads the open pages
// so that they come straight from the network. It can be deleted once old
// installations are no longer a concern.

self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', e => e.waitUntil((async () => {
  var cacheNames = await self.caches.keys();
  await Promise.all(cacheNames.map(name => self.caches.delete(name)));

  await self.registration.unregister();

  var clients = await self.clients.matchAll({type: 'window'});
  clients.forEach(client => client.navigate(client.url));
})()));
