Ambition alone doesn't cut it. Be incisive. 

**Sheidan** is the framework for:
 - Solving hard web problems with out-of-the-box tools.
 - Building apps with clearly-written TypeScript plugins.
 - Scaling to cloud-size with profiling and config, not full rewrites.


## Prerequisites

 - [Go](https://go.dev/doc/install)
 - [Node](https://nodejs.org/en/download)
 - [DCDC](https://github.com/cybtachyon/dcdc) _Optional_ CLI tool for cloud projects.


## Getting Started

### DCDC
```bash
dcdc sheidan new my-project
```

### CLI

```bash
go install https://github.com/cybtachyon/sheidan
sheidan new my-project
```

## Features

 - **Plugin-based Design**: No need to learn an entire framework in one day.
   Start from an example plugin and build the features you need now.
 - **Vue UI as First-class Components:** Coming from React or Vue is super easy,
   write your client-side components as usual and get server-side rendering too.
 - **Unified Single Component Features:** Write your feature's business logic in
   one file and specify what synchronizes where, all with just an annotation.
 - **Write for Speed First and Scale Second:** Built-in profiling tools let you
   focus on shipping features, so you can profile them in the real world and
   then select a scaling strategy or add your own.
 - **Proven Frameworks Under the Hood:** Add your own middleware stacks to Gin
   with a plugin, or extend the GORM persistence layer. Optimize and parallelize
   by adding Sobek streams in their own goroutines.

## Documentation

 - **[Architecture](https://github.com/cybtachyon/sheidan/docs/architecture.md)**
