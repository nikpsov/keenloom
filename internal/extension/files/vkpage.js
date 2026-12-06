(() => {
  const send = error => chrome.runtime.sendMessage({op: 'vk-page', host: location.hostname, path: location.pathname, error}).catch(() => {});
  send(false);
  let reported = false;
  const timer = setInterval(() => {
    const text = ((document.body && document.body.innerText) || '').toLowerCase();
    if (!reported && text.indexOf('unknown method') !== -1) {
      reported = true;
      clearInterval(timer);
      send(true);
    }
  }, 900);
  setTimeout(() => clearInterval(timer), 120000);
})();
