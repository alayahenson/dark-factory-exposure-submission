package main

const dashboardHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Exposure dashboard</title>
  <style>
    body { font: 16px system-ui, sans-serif; margin: 2rem auto; max-width: 70rem; padding: 0 1rem; color: #172033; }
    label { display: inline-block; margin: 0 .75rem .75rem 0; }
    input, select, button { font: inherit; padding: .4rem .6rem; }
    button { cursor: pointer; }
    #summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr)); gap: .75rem; margin: 1.5rem 0; }
    #summary div, .exposure { border: 1px solid #ccd3df; border-radius: .4rem; padding: .75rem; }
    #summary strong { display: block; font-size: 1.4rem; }
    .exposure { display: grid; grid-template-columns: 2fr 1fr 1fr 1fr; gap: .5rem; margin: .4rem 0; }
    [hidden] { display: none !important; }
    #dashboard-error { color: #a11; margin: .75rem 0; }
    @media (max-width: 40rem) { .exposure { grid-template-columns: 1fr 1fr; } }
  </style>
</head>
<body>
  <h1>Exposure dashboard</h1>
  <label>Ops token <input id="dashboard-token" data-testid="dashboard-token" type="password" autocomplete="off"></label>
  <button id="dashboard-open" data-testid="dashboard-open" type="button">Open</button>
  <button id="dashboard-refresh" data-testid="dashboard-refresh" type="button" disabled>Refresh</button>
  <p id="dashboard-error" data-testid="dashboard-error" role="alert" hidden></p>
  <main id="dashboard-data" hidden>
    <section id="summary" aria-label="Fleet summary">
      <div>Day<strong data-testid="summary-day"></strong></div>
      <div>Open exposures<strong data-testid="summary-open-exposures"></strong></div>
      <div>Overdue<strong data-testid="summary-overdue"></strong></div>
      <div>Exploited open<strong data-testid="summary-exploited-open"></strong></div>
      <div>Risk<strong data-testid="summary-risk"></strong></div>
    </section>
    <label>Ecosystem
      <select id="exposures-ecosystem" data-testid="exposures-ecosystem">
        <option value="">All ecosystems</option>
        <option value="plain">plain</option>
        <option value="wren">wren</option>
        <option value="heron">heron</option>
        <option value="crane">crane</option>
      </select>
    </label>
    <section id="exposures" data-testid="exposures" aria-label="Open exposures"></section>
  </main>
  <script>
    (() => {
      const tokenInput = document.querySelector('[data-testid="dashboard-token"]');
      const error = document.querySelector('[data-testid="dashboard-error"]');
      const data = document.querySelector('#dashboard-data');
      const rows = document.querySelector('[data-testid="exposures"]');
      const ecosystem = document.querySelector('[data-testid="exposures-ecosystem"]');
      const refresh = document.querySelector('[data-testid="dashboard-refresh"]');
      let opened = false;
      const showError = (message) => {
        data.hidden = true;
        error.textContent = message;
        error.hidden = false;
      };
      async function load() {
        error.hidden = true;
        data.hidden = true;
        const headers = { Authorization: 'Bearer ' + tokenInput.value };
        const suffix = ecosystem.value ? '?limit=50&ecosystem=' + encodeURIComponent(ecosystem.value) : '?limit=50';
        try {
          const [summaryResponse, exposureResponse] = await Promise.all([
            fetch('/summary', { headers }),
            fetch('/exposures' + suffix, { headers })
          ]);
          if (!summaryResponse.ok || !exposureResponse.ok) {
            throw new Error('The ops token is invalid or could not read the fleet.');
          }
          const summary = await summaryResponse.json();
          const exposureList = await exposureResponse.json();
          document.querySelector('[data-testid="summary-day"]').textContent = String(summary.day);
          document.querySelector('[data-testid="summary-open-exposures"]').textContent = String(summary.open_exposures);
          document.querySelector('[data-testid="summary-overdue"]').textContent = String(summary.overdue);
          document.querySelector('[data-testid="summary-exploited-open"]').textContent = String(summary.exploited_open);
          document.querySelector('[data-testid="summary-risk"]').textContent = String(summary.risk);
          rows.replaceChildren();
          for (const item of exposureList.exposures.slice(0, 50)) {
            const row = document.createElement('article');
            row.className = 'exposure';
            row.dataset.testid = 'exposure-' + item.deployment_id + '/' + item.advisory_id;
            const cell = (suffix, value) => {
              const element = document.createElement('span');
              element.dataset.testid = row.dataset.testid + suffix;
              element.textContent = value;
              row.append(element);
            };
            cell('-package', item.ecosystem + ' ' + item.package);
            cell('-version', item.version);
            cell('-due', String(item.fix_by));
            cell('-state', item.exploited ? 'exploited' : item.overdue ? 'overdue' : 'open');
            rows.append(row);
          }
          opened = true;
          refresh.disabled = false;
          data.hidden = false;
        } catch (e) {
          opened = false;
          refresh.disabled = true;
          rows.replaceChildren();
          showError(e.message);
        }
      }
      document.querySelector('[data-testid="dashboard-open"]').addEventListener('click', load);
      refresh.addEventListener('click', () => { if (opened) load(); });
      ecosystem.addEventListener('change', () => { if (opened) load(); });
    })();
  </script>
</body>
</html>`
