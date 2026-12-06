// Worker that keeps the local database (IndexedDB) up to date.
//
// It downloads the search index, a small list of every discipline with
// current class offerings, and builds the trigram index used by the search
// worker (dbsearch.js). The full details of a discipline (classes, schedules,
// vacancies) are not stored here: they are requested from the API when a
// discipline is added to a plan (see fetchLectureInfo in dbhelpers.js).
//
// It is served as js/dbupdate.bundle.js, which also holds Dexie and
// dbhelpers.js.

self.progress = 0;
self.addProgress = function(prog) {
  self.progress = Math.min(1, self.progress + prog);
  self.postMessage(self.progress);
}

// Fetches a JSON resource, unless the copy identified by the ETag saved under
// etagKey is still current. Returns null when there is nothing new.
async function fetchIfChanged(url, etagKey) {
  var etag = await matruspDB.metadata.get(etagKey);
  var response = await fetchWithTimeout(url, etag ? {headers: {'If-None-Match': etag}} : {});

  if(response.status == 304) return null;
  if(!response.ok) throw new Error(`Server returned code ${response.status} for ${url}`);

  return { data: await response.json(), etag: response.headers.get("ETag") };
}

async function updateIndex() {
  var update = await fetchIfChanged('/api/matrusp/index', 'ETag-index');
  if(!update) return;
  self.addProgress(0.3);

  var lectures = update.data.filter(Boolean);
  var trigrams = buildTrigrams(lectures);
  self.addProgress(0.3);

  // Departments of each unit and units of each campus, for the search options
  var units = {};
  var campi = {};
  lectures.forEach(lecture => {
    if(!units[lecture.unidade]) units[lecture.unidade] = new Set();
    units[lecture.unidade].add(lecture.departamento);

    if(!lecture.campus) return;
    if(!campi[lecture.campus]) campi[lecture.campus] = new Set();
    campi[lecture.campus].add(lecture.unidade);
  });
  var setsToArrays = sets => Object.values(sets).map(set => [...set].sort());

  // Replace everything in a single transaction, so that a search never sees a
  // half-updated database and the old data is kept if anything fails. The
  // operations are queued without awaiting, to stay inside the transaction.
  await matruspDB.transaction('rw',
    matruspDB.lectures, matruspDB.trigrams, matruspDB.units, matruspDB.campi, matruspDB.metadata,
    () => {
      matruspDB.lectures.clear();
      matruspDB.trigrams.clear();
      matruspDB.units.clear();
      matruspDB.campi.clear();

      matruspDB.lectures.bulkPut(lectures);
      matruspDB.trigrams.bulkPut(Object.values(trigrams), Object.keys(trigrams));
      matruspDB.units.bulkPut(setsToArrays(units), Object.keys(units));
      matruspDB.campi.bulkPut(setsToArrays(campi), Object.keys(campi));
      matruspDB.metadata.put(update.etag, 'ETag-index');
    });
  self.addProgress(0.3);
}

async function updateCourses() {
  var update = await fetchIfChanged('/api/matrusp/courses', 'ETag-courses');
  if(!update) return;

  await matruspDB.transaction('rw', matruspDB.courses, matruspDB.metadata, () => {
    matruspDB.courses.clear();
    matruspDB.courses.bulkPut(update.data);
    matruspDB.metadata.put(update.etag, 'ETag-courses');
  });
}

// Builds the weighted trigram index: for each trigram, the score of every
// lecture whose name or code contains it.
function buildTrigrams(lectures) {
  var trigrams = {};
  var counts = {}; // Number of occurrences of each trigram, used in weighting
  var total = 0;

  function addToTrigramList(trigram, lecture) {
    if(!trigrams[trigram]) {
      trigrams[trigram] = {};
      counts[trigram] = 0;
    }
    trigrams[trigram][lecture.codigo] = (trigrams[trigram][lecture.codigo] || 0) + 1;
    counts[trigram]++;
    total++;
  }

  lectures.forEach(lecture => {
    trigramsFromString(changingSpecialCharacters(lecture.nome)).forEach(trigram => addToTrigramList(trigram, lecture));
    trigramsFromString(lecture.codigo).forEach(trigram => addToTrigramList(trigram, lecture));
  });

  // Weight trigrams: the rarer the trigram, the more it is worth
  for(var trigram in trigrams) {
    var weight = Math.sqrt(Math.log(total / counts[trigram]));
    for(var code in trigrams[trigram]) {
      trigrams[trigram][code] = weight * Math.log(1 + trigrams[trigram][code]);
    }
  }

  return trigrams;
}

// The updates are independent: wait for all of them to settle, so that a
// failure in one never closes the worker while another is still running.
var updates = navigator.onLine ? [updateIndex(), updateCourses()] : [];

Promise.allSettled(updates).then(results => {
  results.forEach(result => {
    if(result.status == 'rejected') console.error(result.reason);
  });
  self.postMessage(1);
  self.close();
});
