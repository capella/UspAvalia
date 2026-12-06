// MatrUSP no longer uses a service worker: the browser's HTTP cache is enough,
// and it does not serve an outdated version of the app after a deploy.
//
// This file only exists to remove the service worker that earlier versions
// installed. Browsers that have it fetch this script on their next visit. It
// then:
//
//  1. deletes the old caches.
//  2. waits. On this visit the old service worker has just requested again
//     every file it had cached, about 40 of them, which uses up the requests
//     the server allows a visitor to make at once. Reloading right away would
//     show the server's "too many requests" error instead of the page.
//  3. downloads the page again. It used to be served without cache headers,
//     so the browser's HTTP cache may keep using its old copy for a while,
//     and that copy loads the old scripts. The current page only loads
//     bundles, which the old version never cached.
//  4. unregisters itself and reloads the open pages, which now come from the
//     network.
//
// It can be deleted once old installations are no longer a concern.

// The server allows one more request per second: 20 seconds are enough for
// the page and the page's own requests.
var RELOAD_DELAY = 20000;
var RELOAD_ATTEMPTS = 4;

var sleep = time => new Promise(resolve => setTimeout(resolve, time));

self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', e => e.waitUntil((async () => {
  var cacheNames = await self.caches.keys();
  await Promise.all(cacheNames.map(name => self.caches.delete(name)));

  var clients = await self.clients.matchAll({type: 'window'});
  var pages = new Set([self.registration.scope, self.registration.scope + 'index.html']);
  clients.forEach(client => pages.add(client.url));

  for (var attempt = 0; attempt < RELOAD_ATTEMPTS; attempt++) {
    await sleep(RELOAD_DELAY);
    // cache: 'reload' ignores the HTTP cache and replaces what it has stored
    var responses = await Promise.all([...pages].map(url =>
      fetch(url, {cache: 'reload'}).catch(e => null)
    ));
    if (responses.every(response => response && response.ok)) break;
  }

  await self.registration.unregister();

  clients.forEach(client => client.navigate(client.url));
})()));
