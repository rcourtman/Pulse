# E2E Journey Tests

Orchestrator-authored Playwright tests covering v6 user journeys end-to-end.

These tests are created and maintained by the release orchestrator's L12 lane.
Each file covers one or more related user journeys and is independently runnable.

## Running

```bash
cd tests/integration
npm test -- tests/journeys/
```

`npm test` starts the Docker stack first and stops it afterwards. To use an
instance that is already running, call `npx playwright test tests/journeys/`.
Some journeys skip unless their environment variables are set.

## Conventions

- File naming: `XX-journey-name.spec.ts`
- Use helpers from `../helpers.ts` (`ensureAuthenticated`, `login`, `apiRequest`, `setMockMode`, etc.)
- Use mock mode when a journey needs deterministic data
- Set `PULSE_BASE_URL` to choose the instance. The default is the managed hot-dev shell when it is running, otherwise `localhost:7655`
- Sequential execution (`workers: 1`, `fullyParallel: false`)
