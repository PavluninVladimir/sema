'use strict';

function catalog({pages}) {
  if (pages.length !== 172) throw Error('Ожидается 172 экрана');
  return pages.flatMap(({id, screen, title, ...dimensions}, index) => {
    if (id !== String(index + 1).padStart(3, '0') || (!screen && index < 168))
      throw Error('Неверный экран ' + id);
    return ['desktop', 'mobile'].map(profile => {
      const [width, height] = dimensions[profile];
      const mobile = profile === 'mobile';
      if (width !== (mobile ? 390 : 1440) || !Number.isInteger(height) || height < (mobile ? 844 : 920))
        throw Error('Неверный размер ' + id);
      return {id, screen, title, profile, width, height, key: id + '-' + profile};
    });
  });
}
module.exports = {catalog};

function checkModule(id, heading) {
  const title = {'058':'Курсы валют', '059':'NetSchool'}[id];
  if (title && heading !== title) throw Error('Не загружен модуль ' + title);
}
module.exports.checkModule = checkModule;

// На этих листах OpenPencil в шапке «Чаты» есть одно непрочитанное сообщение.
// Открытие chat:2 меняет состояние общей тестовой БД для следующих запросов.
function captureGroups(queue) {
  const withUnread = new Set([1, 2, 4, 9, 11, 12, 14, 15, 16, 36, 37, 39, 49, 50, 51, 55, 56, 58, 59, 68, 78, 79, 80, 111, 117, 156]);
  const groups = {history:[], unread:[], beforeForumTasks:[], forum:[], normal:[], tasks:[]};
  for (const item of queue) {
    if (['080','084','085'].includes(item.id)) groups.history.push(item);
    else if (item.screen === 'chat:2') groups.forum.push(item);
    else if (item.key === '052-desktop') groups.beforeForumTasks.push(item);
    else if (['052','053','054'].includes(item.id)) groups.tasks.push(item);
    else if (item.profile === 'desktop' && withUnread.has(Number(item.id))) groups.unread.push(item);
    else groups.normal.push(item);
  }
  return groups;
}
module.exports.captureGroups = captureGroups;
