- **`ParseSources` re-parses several changed documents of a known model as one batch.** The
  incremental path updated each changed document on its own, expanding wildcard imports once per
  document; it now installs them together and expands once, so a request that changes many
  documents of a model it parsed before answers in a fraction of the time, with the same result.
