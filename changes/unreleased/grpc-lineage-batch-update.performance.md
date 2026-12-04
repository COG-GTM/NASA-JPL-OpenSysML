- **`ParseSources` rebuilds a known model's workspace when several of its documents change.** The
  incremental path updated each changed document on its own, expanding wildcard imports once per
  document; a request that changes more than one document now builds the workspace over the whole
  set, expanding them once, so a request that changes many documents of a model it parsed before
  answers in a fraction of the time, with the same result. A single changed document is still
  updated in place.
