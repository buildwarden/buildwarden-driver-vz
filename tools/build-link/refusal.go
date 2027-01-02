package main

// refusal is what build-link says, with exit 2, off an Apple Silicon Mac;
// make build-link says the same there without building it.
const refusal = "build-link runs only on an Apple Silicon Mac (vz builds); " +
	"make test and make lint run on any host"
