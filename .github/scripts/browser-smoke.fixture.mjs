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
    'keep reading focus and feedback across browsing and narrow reflow',
    'explore reading statistics and independent histories',
    'preserve edits made before scripts initialize or without scripting',
  ];
  const projects = Object.keys(profiles).map(name => ({ name, id: name, retries: 0, timeout: 20_000 }));
  return { config: { projects }, errors: [], suites: [{ title: 'smoke.spec.mjs', specs: journeys.map(title => ({
    title, ok: true, tests: Object.entries(profiles).map(([projectName, profile]) => ({
      projectName, projectId: projectName, timeout: 20_000, expectedStatus: 'passed', status: 'expected',
      results: [{ status: 'passed', retry: 0, duration: 1234 }],
      annotations: [{ type: 'ziba-profile', description: JSON.stringify(profile) }],
    })),
  })) }] };
}
