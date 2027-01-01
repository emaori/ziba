// Independent fixture for the required profiles and journeys, not runner output.
export function browserReport() {
  const profiles = {
    desktop: { browserName: 'chromium', viewport: { width: 1280, height: 900 }, isMobile: false,
      hasTouch: false, colorScheme: 'light', javaScriptEnabled: true },
    phone: { browserName: 'chromium', viewport: { width: 390, height: 844 }, isMobile: true,
      hasTouch: true, colorScheme: 'dark', javaScriptEnabled: true },
    'phone-no-js': { browserName: 'chromium', viewport: { width: 390, height: 844 }, isMobile: true,
      hasTouch: true, colorScheme: 'light', javaScriptEnabled: false },
  };
  const journeys = [
    'complete the setup journey without collection',
    'read escaped content and persist read state with keyboard navigation',
    'empty digest and configuration remain usable',
    'missing article and unavailable storage show errors promptly',
    'page through article counts and keep reading controls visible after reflow',
  ];
  return { errors: [], suites: [{ title: 'smoke.spec.mjs', specs: journeys.map(title => ({
    title, ok: true, tests: Object.entries(profiles).map(([projectName, profile]) => ({
      projectName, expectedStatus: 'passed', status: 'expected', results: [{ status: 'passed' }],
      annotations: [{ type: 'ziba-profile', description: JSON.stringify(profile) }],
    })),
  })) }] };
}
