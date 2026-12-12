module.exports = {
  testDir: '.',
  testMatch: 'gallery.spec.js',
  timeout: 60000,
  fullyParallel: true,
  use: { browserName: 'chromium', headless: true, viewport: { width: 1440, height: 1000 } },
}
