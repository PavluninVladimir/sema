const id = new URLSearchParams(location.search).get('call');
const status = document.getElementById('status');
const start = document.getElementById('start');
let media, audio, socket, cursor;

function stop() {
  media?.getTracks().forEach(track => track.stop());
  media = null;
  if (socket && socket.readyState < WebSocket.CLOSING) socket.close();
  if (audio && audio.state !== 'closed') audio.close().catch(() => {});
  socket = audio = null;
  start.disabled = false;
}

start.addEventListener('click', async () => {
  start.disabled = true;
  try {
    if (!id || !navigator.mediaDevices) throw new Error('Микрофон недоступен. Откройте Сёму по HTTPS.');
    audio = new AudioContext({ sampleRate: 24000 });
    await audio.resume();
    if (audio.sampleRate !== 24000) throw new Error('Браузер не поддерживает формат звука звонка.');
    media = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, channelCount: 1 } });
    await audio.audioWorklet.addModule('/api/phone/media?asset=worklet');
    const input = audio.createMediaStreamSource(media);
    const capture = new AudioWorkletNode(audio, 'phone-capture', { numberOfOutputs: 0 });
    input.connect(capture);
    const endpoint = new URL('/api/phone/media', location.href);
    endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    endpoint.search = new URLSearchParams({ stream: '1', call: id });
    socket = new WebSocket(endpoint);
    socket.binaryType = 'arraybuffer';
    cursor = audio.currentTime + 0.06;
    socket.onopen = () => { status.textContent = 'Звук подключён'; };
    socket.onclose = () => {
      status.textContent = 'Звуковое соединение закрыто';
      stop();
    };
    socket.onmessage = ({ data }) => {
      if (!audio || !(data instanceof ArrayBuffer) || data.byteLength % 2) return;
      const pcm = new Int16Array(data);
      if (!pcm.length) return;
      if (cursor < audio.currentTime) cursor = audio.currentTime + 0.04;
      if (cursor > audio.currentTime + 0.35) return;
      const buffer = audio.createBuffer(1, pcm.length, 24000);
      const channel = buffer.getChannelData(0);
      for (let i = 0; i < pcm.length; i++) channel[i] = pcm[i] / 32768;
      const player = audio.createBufferSource();
      player.buffer = buffer;
      player.connect(audio.destination);
      player.start(cursor);
      cursor += buffer.duration;
    };
    capture.port.onmessage = ({ data }) => {
      if (socket?.readyState === WebSocket.OPEN && socket.bufferedAmount < 11520) socket.send(data);
    };
  } catch (error) {
    stop();
    status.textContent = error.message || 'Подключение звука не удалось';
  }
});

document.getElementById('hangup').addEventListener('click', async () => {
  const response = await fetch('/api/action', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'phone_hangup', screen: 'settings:phone', target: id }),
  }).catch(() => null);
  if (response?.ok) {
    stop();
    status.textContent = 'Звонок завершён';
  } else {
    status.textContent = 'Телефон не подтвердил завершение звонка';
  }
});

window.addEventListener('pagehide', stop);
