const byId = id => document.getElementById(id);
const labels = {archive: 'Архив', module: 'Модуль', entrypoint: 'Точка входа', build: 'Сборка', vet: 'go vet'};
const statuses = {passed: 'Пройдено', failed: 'Ошибка', skipped: 'Пропущено', pending: 'Ожидает проверки'};
const yesNo = v => v == null ? '—' : (v ? 'Да' : 'Нет');

async function request(path, options) {
  const response = await fetch(path, options);
  const data = await response.json();
  if (!response.ok) {
    const id = data.submission?.id;
    throw new Error(`${response.status}: ${data.error}${id ? ` · Сдача ${id}` : ''}`);
  }
  return data;
}

function showReport(report) {
  byId('card').hidden = false;
  byId('verdict').textContent = `Собралось: ${yesNo(report.built)}. Все проверки пройдены: ${yesNo(report.success)}.`;
  byId('report-id').textContent = report.submission_id;
  byId('steps').replaceChildren();
  for (const step of report.steps) {
    const item = document.createElement('li');
    item.dataset.status = step.status;
    item.textContent = `${labels[step.name]} — ${statuses[step.status]}`;
    const log = document.createElement('pre');
    log.textContent = step.detail || '';
    item.append(log);
    byId('steps').append(item);
  }
}

async function summary() {
  const assignment = byId('lookup').elements.assignment.value.trim();
  const rows = byId('rows');
  rows.replaceChildren();
  byId('count').textContent = 'Загрузка…';
  try {
    const data = await request(`/assignments/${encodeURIComponent(assignment)}/reports`);
    byId('count').textContent = `Всего: ${data.length} · Успешных: ${data.filter(x => x.success).length}`;
    for (const sub of data) {
      const tr = rows.insertRow();
      for (const value of [sub.student, sub.filename, new Date(sub.created_at).toLocaleString(), yesNo(sub.built), statuses[sub.status]]) {
        tr.insertCell().textContent = value;
      }
      const pending = sub.status === 'pending';
      const button = document.createElement('button');
      button.textContent = pending ? 'Проверить' : 'Открыть';
      button.onclick = async () => {
        button.disabled = true;
        byId('message').textContent = pending ? 'Идёт проверка…' : '';
        try {
          showReport(pending
            ? await request(`/submissions/${sub.id}/analyze`, {method: 'POST'})
            : await request(`/reports/${sub.id}`));
          byId('message').textContent = '';
          byId('card').scrollIntoView();
          if (pending) await summary();
        } catch (error) { byId('message').textContent = error.message; }
        finally { button.disabled = false; }
      };
      tr.insertCell().append(button);
    }
  } catch (error) { byId('count').textContent = error.message; }
}

byId('lookup').onsubmit = event => { event.preventDefault(); summary(); };
byId('sample').onchange = () => { byId('own').hidden = Boolean(byId('sample').value); };
byId('upload').onsubmit = async event => {
  event.preventDefault();
  const button = event.submitter || byId('upload').querySelector('button');
  button.disabled = true;
  byId('card').hidden = true;
  byId('message').textContent = 'Идёт проверка. На небольшом сервере сборка может занять до двух минут.';
  const body = new FormData(byId('upload'));
  byId('lookup').elements.assignment.value = body.get('assignment');
  try {
    const sample = byId('sample').value;
    if (sample) {
      const res = await fetch(`/examples/${sample}`);
      if (!res.ok) throw new Error('Не удалось загрузить пример');
      body.set('file', await res.blob(), sample);
    } else {
      const file = byId('file').files[0];
      if (!file) throw new Error('Выберите ZIP');
      body.set('file', file);
    }
    const result = await request('/submissions', {method: 'POST', body});
    showReport(result.report);
    byId('message').textContent = 'Отчёт сохранён.';
  } catch (error) { byId('message').textContent = error.message; }
  finally { button.disabled = false; await summary(); }
};
summary();
