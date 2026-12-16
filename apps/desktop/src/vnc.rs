use std::io::{self, Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{Receiver, Sender, TryRecvError, channel};
use std::sync::{Arc, Mutex, OnceLock};
use std::time::{Duration, Instant};

use flate2::{Decompress, FlushDecompress};
use futures::channel::mpsc;
use gpui::RenderImage;
use tungstenite::client::IntoClientRequest;
use tungstenite::handshake::HandshakeError;
use tungstenite::http::HeaderValue;
use tungstenite::{Bytes, Message, WebSocket};

use crate::api::{self, Client};

const ENCODING_RAW: i32 = 0;
const ENCODING_COPY_RECT: i32 = 1;
const ENCODING_ZRLE: i32 = 16;
const ENCODING_DESKTOP_SIZE: i32 = -223;
const POLL_INTERVAL: Duration = Duration::from_millis(8);
const HANDSHAKE_TIMEOUT: Duration = Duration::from_secs(20);
const MAX_DIMENSION: u16 = 8192;
const MAX_CUT_TEXT: usize = 8 * 1024 * 1024;

pub const BUTTON_LEFT: u8 = 1;
pub const BUTTON_MIDDLE: u8 = 2;
pub const BUTTON_RIGHT: u8 = 4;
pub const WHEEL_UP: u8 = 8;
pub const WHEEL_DOWN: u8 = 16;
pub const WHEEL_LEFT: u8 = 32;
pub const WHEEL_RIGHT: u8 = 64;

#[derive(Clone, Debug, PartialEq)]
pub enum Status {
    Connecting,
    Live,
    Reconnecting(String),
    Unavailable(String),
    Failed(String),
}

#[derive(Clone, Copy, Default, Debug)]
pub struct Throughput {
    pub bytes_per_second: f64,
    pub updates_per_second: f64,
}

pub enum Feed {
    Status(Status),
    Frame,
    Throughput(Throughput),
    Clipboard(String),
}

#[derive(Clone, Debug)]
pub enum Input {
    Pointer { x: u16, y: u16, buttons: u8 },
    Key { keysym: u32, down: bool },
    Clipboard(String),
    FullRefresh,
}

pub struct Connection {
    inputs: Sender<Input>,
    stop: Arc<AtomicBool>,
    latest: Arc<Mutex<Option<Arc<RenderImage>>>>,
}

impl Connection {
    pub fn open(client: &Client, sandbox_id: &str) -> (Self, mpsc::UnboundedReceiver<Feed>) {
        let (inputs, input_rx) = channel();
        let (feed, feed_rx) = mpsc::unbounded();
        let stop = Arc::new(AtomicBool::new(false));
        let latest = Arc::new(Mutex::new(None));
        let worker = Worker {
            url: vnc_url(&client.base, sandbox_id),
            token: client.token().to_string(),
            inputs: input_rx,
            feed,
            stop: stop.clone(),
            latest: latest.clone(),
        };
        std::thread::Builder::new().name("ent-desktop-vnc".into()).spawn(move || worker.run()).ok();
        (Self { inputs, stop, latest }, feed_rx)
    }

    pub fn send(&self, input: Input) {
        let _ = self.inputs.send(input);
    }

    pub fn take_frame(&self) -> Option<Arc<RenderImage>> {
        self.latest.lock().ok()?.take()
    }
}

impl Drop for Connection {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::Relaxed);
    }
}

fn vnc_url(base: &str, sandbox_id: &str) -> String {
    let ws_base = if let Some(rest) = base.strip_prefix("https://") {
        format!("wss://{rest}")
    } else if let Some(rest) = base.strip_prefix("http://") {
        format!("ws://{rest}")
    } else {
        format!("wss://{base}")
    };
    format!("{ws_base}{}/vnc", api::sandbox_path(sandbox_id))
}

enum Failure {
    Stopped,
    Retry(String),
    Unavailable(String),
    Fatal(String),
}

impl From<io::Error> for Failure {
    fn from(error: io::Error) -> Self {
        Failure::Retry(error.to_string())
    }
}

impl From<tungstenite::Error> for Failure {
    fn from(error: tungstenite::Error) -> Self {
        Failure::Retry(error.to_string())
    }
}

struct Worker {
    url: String,
    token: String,
    inputs: Receiver<Input>,
    feed: mpsc::UnboundedSender<Feed>,
    stop: Arc<AtomicBool>,
    latest: Arc<Mutex<Option<Arc<RenderImage>>>>,
}

impl Worker {
    fn stopped(&self) -> bool {
        self.stop.load(Ordering::Relaxed) || self.feed.is_closed()
    }

    fn status(&self, status: Status) {
        let _ = self.feed.unbounded_send(Feed::Status(status));
    }

    fn run(self) {
        let mut attempt = 0u32;
        self.status(Status::Connecting);
        loop {
            let mut went_live = false;
            let wait = match self.session(&mut went_live) {
                Err(Failure::Stopped) => return,
                Ok(()) => return,
                Err(Failure::Fatal(message)) => {
                    self.status(Status::Failed(message));
                    return;
                }
                Err(Failure::Unavailable(message)) => {
                    self.status(Status::Unavailable(message));
                    attempt = 0;
                    Duration::from_secs(4)
                }
                Err(Failure::Retry(message)) => {
                    if self.stopped() {
                        return;
                    }
                    attempt = if went_live { 0 } else { attempt + 1 };
                    log::info!("desktop connection dropped: {message}");
                    self.status(Status::Reconnecting(message));
                    Duration::from_millis(250 * 2u64.pow(attempt.min(6))).min(Duration::from_secs(10))
                }
            };
            let until = Instant::now() + wait;
            while Instant::now() < until {
                if self.stopped() {
                    return;
                }
                while self.inputs.try_recv().is_ok() {}
                std::thread::sleep(Duration::from_millis(50));
            }
        }
    }

    fn session(&self, went_live: &mut bool) -> Result<(), Failure> {
        let ws = connect(&self.url, &self.token)?;
        let mut wire = Wire {
            ws,
            buffer: Bytes::new(),
            position: 0,
            worker: self,
            received: 0,
            pending_refresh: false,
            zrle: Zrle::new(),
        };
        let mut screen = wire.handshake()?;
        wire.ws.get_ref().tcp().set_read_timeout(Some(POLL_INTERVAL))?;
        *went_live = true;
        self.status(Status::Live);
        self.publish(&screen);
        let mut updates = 0u32;
        let mut window_start = Instant::now();
        let mut window_bytes = 0u64;
        loop {
            let message = wire.u8()?;
            match message {
                0 => {
                    let changed = wire.framebuffer_update(&mut screen)?;
                    updates += 1;
                    if changed {
                        wire.wait_until_shown()?;
                        self.publish(&screen);
                    }
                    let incremental = !std::mem::take(&mut wire.pending_refresh);
                    wire.send(request_update(incremental, screen.width, screen.height))?;
                }
                1 => {
                    wire.skip(1)?;
                    wire.u16()?;
                    let count = wire.u16()? as usize;
                    wire.skip(count * 6)?;
                }
                2 => {}
                3 => {
                    wire.skip(3)?;
                    let length = wire.u32()? as i32;
                    let size = length.unsigned_abs() as usize;
                    if length < 0 || size > MAX_CUT_TEXT {
                        wire.skip(size)?;
                    } else {
                        let text = latin1_to_string(&wire.bytes(size)?);
                        let _ = self.feed.unbounded_send(Feed::Clipboard(text));
                    }
                }
                other => return Err(Failure::Retry(format!("the desktop sent an unknown message ({other})"))),
            }
            let elapsed = window_start.elapsed();
            if elapsed >= Duration::from_secs(1) {
                let seconds = elapsed.as_secs_f64();
                let throughput = Throughput {
                    bytes_per_second: (wire.received - window_bytes) as f64 / seconds,
                    updates_per_second: updates as f64 / seconds,
                };
                log::info!("desktop {:.0} KB/s, {:.1} updates/s", throughput.bytes_per_second / 1024., throughput.updates_per_second);
                let _ = self.feed.unbounded_send(Feed::Throughput(throughput));
                window_bytes = wire.received;
                updates = 0;
                window_start = Instant::now();
            }
        }
    }

    fn publish(&self, screen: &Screen) {
        let Some(buffer) = image::RgbaImage::from_raw(screen.width as u32, screen.height as u32, screen.pixels.clone()) else {
            return;
        };
        let image = Arc::new(RenderImage::new(vec![image::Frame::new(buffer)]));
        let Ok(mut slot) = self.latest.lock() else { return };
        *slot = Some(image);
        drop(slot);
        let _ = self.feed.unbounded_send(Feed::Frame);
    }
}

#[allow(deprecated)]
fn tls_config() -> Result<Arc<rustls::ClientConfig>, Failure> {
    static CONFIG: OnceLock<Result<Arc<rustls::ClientConfig>, String>> = OnceLock::new();
    CONFIG
        .get_or_init(|| {
            let roots = rustls::RootCertStore { roots: webpki_roots::TLS_SERVER_ROOTS.to_vec() };
            rustls::ClientConfig::builder_with_provider(Arc::new(rustls::crypto::ring::default_provider()))
                .with_safe_default_protocol_versions()
                .map(|builder| Arc::new(builder.with_root_certificates(roots).with_no_client_auth()))
                .map_err(|e| e.to_string())
        })
        .clone()
        .map_err(Failure::Fatal)
}

enum Transport {
    Plain(TcpStream),
    Tls(Box<rustls::StreamOwned<rustls::ClientConnection, TcpStream>>),
}

impl Transport {
    fn tcp(&self) -> &TcpStream {
        match self {
            Transport::Plain(tcp) => tcp,
            Transport::Tls(tls) => &tls.sock,
        }
    }
}

impl Read for Transport {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        match self {
            Transport::Plain(tcp) => tcp.read(buf),
            Transport::Tls(tls) => tls.read(buf),
        }
    }
}

impl Write for Transport {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        match self {
            Transport::Plain(tcp) => tcp.write(buf),
            Transport::Tls(tls) => tls.write(buf),
        }
    }

    fn flush(&mut self) -> io::Result<()> {
        match self {
            Transport::Plain(tcp) => tcp.flush(),
            Transport::Tls(tls) => tls.flush(),
        }
    }
}

fn connect(url: &str, token: &str) -> Result<WebSocket<Transport>, Failure> {
    let mut request = url.into_client_request().map_err(|e| Failure::Fatal(format!("Bad server address: {e}")))?;
    let headers = request.headers_mut();
    if let Ok(value) = HeaderValue::from_str(&format!("Bearer {token}")) {
        headers.insert("Authorization", value);
    }
    headers.insert("Sec-WebSocket-Protocol", HeaderValue::from_static("binary"));
    headers.insert("User-Agent", HeaderValue::from_static(concat!("ent-desktop/", env!("CARGO_PKG_VERSION"))));
    let uri = request.uri().clone();
    let secure = uri.scheme_str() == Some("wss");
    let host = uri.host().unwrap_or_default().trim_start_matches('[').trim_end_matches(']').to_string();
    let port = uri.port_u16().unwrap_or(if secure { 443 } else { 80 });
    let addresses: Vec<_> = (host.as_str(), port)
        .to_socket_addrs()
        .map_err(|e| Failure::Retry(format!("Could not reach the ent server: {e}")))?
        .collect();
    let mut last_error = None;
    let mut tcp = None;
    for address in addresses {
        match TcpStream::connect_timeout(&address, Duration::from_secs(10)) {
            Ok(stream) => {
                tcp = Some(stream);
                break;
            }
            Err(error) => last_error = Some(error),
        }
    }
    let tcp = tcp.ok_or_else(|| Failure::Retry(format!("Could not reach the ent server: {}", last_error.map(|e| e.to_string()).unwrap_or_default())))?;
    tcp.set_nodelay(true)?;
    tcp.set_read_timeout(Some(HANDSHAKE_TIMEOUT))?;
    tcp.set_write_timeout(Some(HANDSHAKE_TIMEOUT))?;
    let transport = if secure {
        let name = rustls::pki_types::ServerName::try_from(host.clone()).map_err(|e| Failure::Fatal(format!("Bad server name: {e}")))?;
        let connection = rustls::ClientConnection::new(tls_config()?, name).map_err(|e| Failure::Retry(e.to_string()))?;
        Transport::Tls(Box::new(rustls::StreamOwned::new(connection, tcp)))
    } else {
        Transport::Plain(tcp)
    };
    match tungstenite::client(request, transport) {
        Ok((ws, _)) => Ok(ws),
        Err(HandshakeError::Failure(tungstenite::Error::Http(response))) => {
            let status = response.status().as_u16();
            let detail = response
                .body()
                .as_deref()
                .and_then(|body| serde_json::from_slice::<serde_json::Value>(body).ok())
                .and_then(|v| v.get("error").and_then(|e| e.as_str()).map(String::from))
                .unwrap_or_default();
            Err(match status {
                401 | 403 => Failure::Fatal("Your sign-in does not allow opening this desktop. Sign in again.".into()),
                404 => Failure::Fatal("This sandbox no longer exists.".into()),
                409 => Failure::Unavailable(if detail.is_empty() { "The desktop is not available right now.".into() } else { detail }),
                _ => Failure::Retry(if detail.is_empty() { format!("The server answered {status}") } else { detail }),
            })
        }
        Err(HandshakeError::Failure(error)) => Err(error.into()),
        Err(HandshakeError::Interrupted(_)) => Err(Failure::Retry("The connection timed out".into())),
    }
}

struct Screen {
    width: u16,
    height: u16,
    pixels: Vec<u8>,
}

impl Screen {
    fn new(width: u16, height: u16) -> Self {
        let mut pixels = vec![0u8; width as usize * height as usize * 4];
        for pixel in pixels.chunks_exact_mut(4) {
            pixel[3] = 255;
        }
        Self { width, height, pixels }
    }

    fn contains(&self, x: u16, y: u16, w: u16, h: u16) -> bool {
        x as u32 + w as u32 <= self.width as u32 && y as u32 + h as u32 <= self.height as u32
    }

    fn offset(&self, x: usize, y: usize) -> usize {
        (y * self.width as usize + x) * 4
    }

    fn fill(&mut self, x: usize, y: usize, w: usize, h: usize, pixel: [u8; 4]) {
        for row in y..y + h {
            let start = self.offset(x, row);
            for chunk in self.pixels[start..start + w * 4].chunks_exact_mut(4) {
                chunk.copy_from_slice(&pixel);
            }
        }
    }

    fn copy_rect(&mut self, src_x: usize, src_y: usize, x: usize, y: usize, w: usize, h: usize) {
        let row_bytes = w * 4;
        let rows: Box<dyn Iterator<Item = usize>> = if src_y < y { Box::new((0..h).rev()) } else { Box::new(0..h) };
        for row in rows {
            let from = self.offset(src_x, src_y + row);
            let to = self.offset(x, y + row);
            self.pixels.copy_within(from..from + row_bytes, to);
        }
    }
}

struct Wire<'a> {
    ws: WebSocket<Transport>,
    buffer: Bytes,
    position: usize,
    worker: &'a Worker,
    received: u64,
    pending_refresh: bool,
    zrle: Zrle,
}

impl Wire<'_> {
    fn fill(&mut self) -> Result<(), Failure> {
        loop {
            if self.worker.stopped() {
                return Err(Failure::Stopped);
            }
            self.flush_inputs()?;
            match self.ws.read() {
                Ok(Message::Binary(bytes)) => {
                    if bytes.is_empty() {
                        continue;
                    }
                    self.received += bytes.len() as u64;
                    self.buffer = bytes;
                    self.position = 0;
                    return Ok(());
                }
                Ok(Message::Close(_)) => return Err(Failure::Retry("The desktop closed the connection".into())),
                Ok(_) => continue,
                Err(tungstenite::Error::Io(error)) if matches!(error.kind(), io::ErrorKind::WouldBlock | io::ErrorKind::TimedOut) => continue,
                Err(error) => return Err(error.into()),
            }
        }
    }

    fn wait_until_shown(&mut self) -> Result<(), Failure> {
        loop {
            if self.worker.stopped() {
                return Err(Failure::Stopped);
            }
            if self.worker.latest.lock().map(|slot| slot.is_none()).unwrap_or(true) {
                return Ok(());
            }
            self.flush_inputs()?;
            std::thread::sleep(Duration::from_millis(3));
        }
    }

    fn flush_inputs(&mut self) -> Result<(), Failure> {
        let mut out = Vec::new();
        let mut last_pointer: Option<(u16, u16, u8)> = None;
        loop {
            match self.worker.inputs.try_recv() {
                Ok(Input::Pointer { x, y, buttons }) => {
                    if let Some((_, _, previous)) = last_pointer {
                        if previous != buttons {
                            push_pointer(&mut out, last_pointer.take().unwrap_or_default());
                        }
                    }
                    last_pointer = Some((x, y, buttons));
                }
                Ok(Input::Key { keysym, down }) => {
                    if let Some(pointer) = last_pointer.take() {
                        push_pointer(&mut out, pointer);
                    }
                    out.push(4);
                    out.push(down as u8);
                    out.extend_from_slice(&[0, 0]);
                    out.extend_from_slice(&keysym.to_be_bytes());
                }
                Ok(Input::Clipboard(text)) => {
                    if let Some(pointer) = last_pointer.take() {
                        push_pointer(&mut out, pointer);
                    }
                    out.extend_from_slice(&client_cut_text(&text));
                }
                Ok(Input::FullRefresh) => self.pending_refresh = true,
                Err(TryRecvError::Empty) | Err(TryRecvError::Disconnected) => break,
            }
        }
        if let Some(pointer) = last_pointer {
            push_pointer(&mut out, pointer);
        }
        if !out.is_empty() {
            self.send(out)?;
        }
        Ok(())
    }

    fn send(&mut self, bytes: Vec<u8>) -> Result<(), Failure> {
        self.ws.send(Message::Binary(bytes.into()))?;
        Ok(())
    }

    fn read_into(&mut self, mut out: &mut [u8]) -> Result<(), Failure> {
        while !out.is_empty() {
            if self.position >= self.buffer.len() {
                self.fill()?;
            }
            let available = (self.buffer.len() - self.position).min(out.len());
            out[..available].copy_from_slice(&self.buffer[self.position..self.position + available]);
            self.position += available;
            out = &mut out[available..];
        }
        Ok(())
    }

    fn bytes(&mut self, count: usize) -> Result<Vec<u8>, Failure> {
        let mut out = vec![0u8; count];
        self.read_into(&mut out)?;
        Ok(out)
    }

    fn skip(&mut self, mut count: usize) -> Result<(), Failure> {
        while count > 0 {
            if self.position >= self.buffer.len() {
                self.fill()?;
            }
            let available = (self.buffer.len() - self.position).min(count);
            self.position += available;
            count -= available;
        }
        Ok(())
    }

    fn u8(&mut self) -> Result<u8, Failure> {
        let mut b = [0u8; 1];
        self.read_into(&mut b)?;
        Ok(b[0])
    }

    fn u16(&mut self) -> Result<u16, Failure> {
        let mut b = [0u8; 2];
        self.read_into(&mut b)?;
        Ok(u16::from_be_bytes(b))
    }

    fn u32(&mut self) -> Result<u32, Failure> {
        let mut b = [0u8; 4];
        self.read_into(&mut b)?;
        Ok(u32::from_be_bytes(b))
    }

    fn reason(&mut self) -> Result<String, Failure> {
        let length = self.u32()? as usize;
        let text = self.bytes(length.min(4096))?;
        Ok(String::from_utf8_lossy(&text).into_owned())
    }

    fn handshake(&mut self) -> Result<Screen, Failure> {
        let version = self.bytes(12)?;
        if !version.starts_with(b"RFB 003.") {
            return Err(Failure::Retry("The desktop did not answer like a VNC server".into()));
        }
        let minor = String::from_utf8_lossy(&version[8..11]).parse::<u32>().unwrap_or(3);
        if minor >= 8 {
            self.send(b"RFB 003.008\n".to_vec())?;
            let count = self.u8()?;
            if count == 0 {
                let reason = self.reason()?;
                return Err(Failure::Retry(format!("The desktop refused the connection: {reason}")));
            }
            let types = self.bytes(count as usize)?;
            if !types.contains(&1) {
                return Err(Failure::Fatal("The desktop asks for a password, which this app does not support yet".into()));
            }
            self.send(vec![1])?;
            if self.u32()? != 0 {
                let reason = self.reason()?;
                return Err(Failure::Retry(format!("The desktop refused the connection: {reason}")));
            }
        } else {
            self.send(b"RFB 003.003\n".to_vec())?;
            if self.u32()? != 1 {
                return Err(Failure::Fatal("The desktop asks for a password, which this app does not support yet".into()));
            }
        }
        self.send(vec![1])?;
        let width = self.u16()?;
        let height = self.u16()?;
        self.skip(16)?;
        let name_length = self.u32()? as usize;
        self.skip(name_length)?;
        if width == 0 || height == 0 || width > MAX_DIMENSION || height > MAX_DIMENSION {
            return Err(Failure::Retry(format!("The desktop reported an unusable size ({width}×{height})")));
        }
        let mut setup = vec![0u8, 0, 0, 0, 32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0];
        let encodings = [ENCODING_ZRLE, ENCODING_COPY_RECT, ENCODING_RAW, ENCODING_DESKTOP_SIZE];
        setup.extend_from_slice(&[2, 0]);
        setup.extend_from_slice(&(encodings.len() as u16).to_be_bytes());
        for encoding in encodings {
            setup.extend_from_slice(&encoding.to_be_bytes());
        }
        setup.extend_from_slice(&request_update(false, width, height));
        self.send(setup)?;
        Ok(Screen::new(width, height))
    }

    fn framebuffer_update(&mut self, screen: &mut Screen) -> Result<bool, Failure> {
        self.skip(1)?;
        let count = self.u16()?;
        let mut changed = false;
        for _ in 0..count {
            let x = self.u16()?;
            let y = self.u16()?;
            let w = self.u16()?;
            let h = self.u16()?;
            let encoding = self.u32()? as i32;
            if encoding == ENCODING_DESKTOP_SIZE {
                if w == 0 || h == 0 || w > MAX_DIMENSION || h > MAX_DIMENSION {
                    return Err(Failure::Retry(format!("The desktop reported an unusable size ({w}×{h})")));
                }
                *screen = Screen::new(w, h);
                changed = true;
                continue;
            }
            if !screen.contains(x, y, w, h) {
                return Err(Failure::Retry("The desktop sent a picture outside the screen".into()));
            }
            let (x, y, w, h) = (x as usize, y as usize, w as usize, h as usize);
            match encoding {
                ENCODING_RAW => self.raw(screen, x, y, w, h)?,
                ENCODING_COPY_RECT => {
                    let src_x = self.u16()?;
                    let src_y = self.u16()?;
                    if !screen.contains(src_x, src_y, w as u16, h as u16) {
                        return Err(Failure::Retry("The desktop sent a copy outside the screen".into()));
                    }
                    screen.copy_rect(src_x as usize, src_y as usize, x, y, w, h);
                }
                ENCODING_ZRLE => {
                    let length = self.u32()? as usize;
                    let compressed = self.bytes(length)?;
                    self.zrle.decode(&compressed, screen, x, y, w, h)?;
                }
                other => return Err(Failure::Retry(format!("The desktop used an unsupported encoding ({other})"))),
            }
            changed = true;
        }
        Ok(changed)
    }

    fn raw(&mut self, screen: &mut Screen, x: usize, y: usize, w: usize, h: usize) -> Result<(), Failure> {
        for row in y..y + h {
            let start = screen.offset(x, row);
            self.read_into(&mut screen.pixels[start..start + w * 4])?;
            for pixel in screen.pixels[start..start + w * 4].chunks_exact_mut(4) {
                pixel[3] = 255;
            }
        }
        Ok(())
    }
}

fn push_pointer(out: &mut Vec<u8>, (x, y, buttons): (u16, u16, u8)) {
    out.push(5);
    out.push(buttons);
    out.extend_from_slice(&x.to_be_bytes());
    out.extend_from_slice(&y.to_be_bytes());
}

fn latin1_to_string(bytes: &[u8]) -> String {
    bytes.iter().map(|&byte| byte as char).collect()
}

fn client_cut_text(text: &str) -> Vec<u8> {
    let latin1: Vec<u8> = text.replace("\r\n", "\n").chars().map(|c| u8::try_from(u32::from(c)).unwrap_or(b'?')).collect();
    let mut out = vec![6u8, 0, 0, 0];
    out.extend_from_slice(&(latin1.len() as u32).to_be_bytes());
    out.extend_from_slice(&latin1);
    out
}

fn request_update(incremental: bool, width: u16, height: u16) -> Vec<u8> {
    let mut out = vec![3u8, incremental as u8, 0, 0, 0, 0];
    out.extend_from_slice(&width.to_be_bytes());
    out.extend_from_slice(&height.to_be_bytes());
    out
}

struct Zrle {
    inflater: Decompress,
    output: Vec<u8>,
}

struct Tile<'a> {
    data: &'a [u8],
    position: usize,
}

impl Tile<'_> {
    fn u8(&mut self) -> Result<u8, Failure> {
        let byte = *self.data.get(self.position).ok_or_else(truncated)?;
        self.position += 1;
        Ok(byte)
    }

    fn pixel(&mut self) -> Result<[u8; 4], Failure> {
        let bytes = self.data.get(self.position..self.position + 3).ok_or_else(truncated)?;
        self.position += 3;
        Ok([bytes[0], bytes[1], bytes[2], 255])
    }

    fn palette(&mut self, size: usize) -> Result<Vec<[u8; 4]>, Failure> {
        (0..size).map(|_| self.pixel()).collect()
    }

    fn run_length(&mut self) -> Result<usize, Failure> {
        let mut length = 1usize;
        loop {
            let byte = self.u8()?;
            length += byte as usize;
            if byte != 255 {
                return Ok(length);
            }
        }
    }
}

fn truncated() -> Failure {
    Failure::Retry("The desktop sent a damaged picture".into())
}

impl Zrle {
    fn new() -> Self {
        Self { inflater: Decompress::new(true), output: Vec::new() }
    }

    fn inflate(&mut self, compressed: &[u8]) -> Result<(), Failure> {
        self.output.clear();
        let mut input = compressed;
        loop {
            if self.output.capacity() - self.output.len() < 64 * 1024 {
                self.output.reserve(256 * 1024);
            }
            let before_in = self.inflater.total_in();
            let before_out = self.inflater.total_out();
            self.inflater
                .decompress_vec(input, &mut self.output, FlushDecompress::Sync)
                .map_err(|e| Failure::Retry(format!("The desktop sent a damaged picture: {e}")))?;
            let consumed = (self.inflater.total_in() - before_in) as usize;
            let produced = self.inflater.total_out() - before_out;
            input = &input[consumed..];
            let room_left = self.output.len() < self.output.capacity();
            if (input.is_empty() && room_left) || (consumed == 0 && produced == 0) {
                return Ok(());
            }
        }
    }

    fn decode(&mut self, compressed: &[u8], screen: &mut Screen, x: usize, y: usize, w: usize, h: usize) -> Result<(), Failure> {
        self.inflate(compressed)?;
        let mut tile = Tile { data: &self.output, position: 0 };
        for tile_y in (y..y + h).step_by(64) {
            let tile_h = 64.min(y + h - tile_y);
            for tile_x in (x..x + w).step_by(64) {
                let tile_w = 64.min(x + w - tile_x);
                decode_tile(&mut tile, screen, tile_x, tile_y, tile_w, tile_h)?;
            }
        }
        Ok(())
    }
}

fn decode_tile(tile: &mut Tile, screen: &mut Screen, x: usize, y: usize, w: usize, h: usize) -> Result<(), Failure> {
    let subencoding = tile.u8()?;
    let total = w * h;
    let put = |screen: &mut Screen, index: usize, count: usize, pixel: [u8; 4]| -> Result<(), Failure> {
        if index + count > total {
            return Err(truncated());
        }
        let mut i = index;
        while i < index + count {
            let row = i / w;
            let column = i % w;
            let span = (w - column).min(index + count - i);
            let start = screen.offset(x + column, y + row);
            for chunk in screen.pixels[start..start + span * 4].chunks_exact_mut(4) {
                chunk.copy_from_slice(&pixel);
            }
            i += span;
        }
        Ok(())
    };
    match subencoding {
        0 => {
            for row in 0..h {
                let bytes = tile.data.get(tile.position..tile.position + w * 3).ok_or_else(truncated)?;
                tile.position += w * 3;
                let start = screen.offset(x, y + row);
                for (out, input) in screen.pixels[start..start + w * 4].chunks_exact_mut(4).zip(bytes.chunks_exact(3)) {
                    out[0] = input[0];
                    out[1] = input[1];
                    out[2] = input[2];
                    out[3] = 255;
                }
            }
        }
        1 => {
            let pixel = tile.pixel()?;
            screen.fill(x, y, w, h, pixel);
        }
        2..=16 => {
            let palette = tile.palette(subencoding as usize)?;
            let bits = match subencoding {
                2 => 1,
                3..=4 => 2,
                _ => 4,
            };
            let mask = (1u8 << bits) - 1;
            for row in 0..h {
                let row_bytes = (w * bits + 7) / 8;
                let bytes = tile.data.get(tile.position..tile.position + row_bytes).ok_or_else(truncated)?;
                tile.position += row_bytes;
                let start = screen.offset(x, y + row);
                for (column, out) in screen.pixels[start..start + w * 4].chunks_exact_mut(4).enumerate() {
                    let bit = column * bits;
                    let index = (bytes[bit / 8] >> (8 - bits - bit % 8)) & mask;
                    out.copy_from_slice(palette.get(index as usize).ok_or_else(truncated)?);
                }
            }
        }
        128 => {
            let mut index = 0;
            while index < total {
                let pixel = tile.pixel()?;
                let length = tile.run_length()?;
                put(screen, index, length, pixel)?;
                index += length;
            }
        }
        130..=255 => {
            let palette = tile.palette(subencoding as usize - 128)?;
            let mut index = 0;
            while index < total {
                let byte = tile.u8()?;
                let pixel = *palette.get((byte & 0x7f) as usize).ok_or_else(truncated)?;
                let length = if byte & 0x80 != 0 { tile.run_length()? } else { 1 };
                put(screen, index, length, pixel)?;
                index += length;
            }
        }
        _ => return Err(truncated()),
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn encodes_client_cut_text_as_latin1() {
        assert_eq!(client_cut_text("hé"), vec![6, 0, 0, 0, 0, 0, 0, 2, b'h', 0xe9]);
        assert_eq!(client_cut_text("a\r\nb"), vec![6, 0, 0, 0, 0, 0, 0, 3, b'a', b'\n', b'b']);
        assert_eq!(client_cut_text("€→"), vec![6, 0, 0, 0, 0, 0, 0, 2, b'?', b'?']);
        assert_eq!(client_cut_text(""), vec![6, 0, 0, 0, 0, 0, 0, 0]);
    }

    #[test]
    fn decodes_server_cut_text_as_latin1() {
        assert_eq!(latin1_to_string(b"plain\n"), "plain\n");
        assert_eq!(latin1_to_string(&[b'c', b'a', b'f', 0xe9, 0xff]), "café\u{ff}");
    }
}
