// the Rich style keeps this file; the Compact style does not. Firebase's getToken() registers /firebase-messaging-sw.js on its own
// when you do NOT pass serviceWorkerRegistration. lib/firebase.ts always passes it, so this file is only a safety
// net: it makes sure there is ever a single push listener and a single place that shows notifications.
importScripts("/sw.js");
