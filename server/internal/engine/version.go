package engine

// RulesVersion identifies the merge and business rules in this package.
// Every device must run the same rules as the server, or their views can
// drift apart. The server sends it in the welcome message and a device on
// other rules reloads to fetch the current engine.
//
// Bump it whenever Apply, Replay or Trip.Check change behaviour.
//
//	1: initial rules
//	2: depot is the fixed start; a route needs >= 1 delivery
//	3: conflicts may open at any step; they block dispatch instead
const RulesVersion = 3
