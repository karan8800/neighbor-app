# Test signing key (for APKs you install yourself)

`neighbor-test.p12` signs the APKs that GitHub Actions builds, so every build has the same signature:
updates install over the old app, and Google sign-in works (Google checks this signature).

- Alias `neighbor`, password `neighbor-test-key` (store and key).
- SHA-1 (add this to the Android OAuth client in Google Cloud):
  `10:DF:29:5E:D5:01:F9:07:96:1C:F7:72:B9:A4:FD:BA:49:2F:10:40`
  (to see it again: run `keytool -list -v -keystore neighbor-test.p12 -storepass neighbor-test-key` )

This key is only for testing. For the Play Store, Google signs the app (Play App Signing) and you
upload with a separate upload key kept as a GitHub secret, never in the repository.
