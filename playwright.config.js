module.exports = {
  testDir: './tests',
  use: { browserName: 'chromium', headless: true, baseURL: 'http://127.0.0.1:18765' },
  webServer: {
    command: "go test -c -o .tools/vyview-browser.test ./internal/demo && exec .tools/vyview-browser.test -test.run='^TestBrowserFixtureServer$'",
    env: { VYVIEW_BROWSER_FIXTURE: '1' },
    url: 'http://127.0.0.1:18765',
    reuseExistingServer: false,
    timeout: 120000,
  },
}
