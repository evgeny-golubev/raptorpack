# Focus: simplification

Code that works but is more complex than it needs to be. Say what the simpler version looks like.

- Abstraction: wrappers that add nothing, a factory or interface for one implementation, pass-through layers, duplicate types with mappers.
- Generalization: generic machinery for one case, config objects for two or three options, extension points nothing uses.
- Indirection: delegate-only methods, builders for simple values, custom types wrapping primitives.
- Future-proofing: unused hooks, internal v1/v2 APIs, flags that are always on or off.
- Fallbacks: paths that never run, legacy modes kept just in case, silent fallbacks that hide errors instead of failing fast.
- Optimization: caches for data read once, custom structures where a map or array works, pools for rare work.
