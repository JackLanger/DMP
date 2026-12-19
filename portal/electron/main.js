import {app, BrowserWindow, shell} from 'electron';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

function createWindow() {
    const window = new BrowserWindow({
        width: 1280,
        height: 800,
        webPreferences: {
            preload: path.join(__dirname, 'preload.js'),
            contextIsolation: true,
            nodeIntegration: false
        }
    });

    window.webContents.setWindowOpenHandler(({url}) => {
        try {
            const target = new URL(url);
            if ((target.protocol === 'https:' || target.protocol === 'http:') && !target.username && !target.password) {
                void shell.openExternal(target.href).catch(console.error);
            }
        } catch {
            // Ignore invalid destinations.
        }
        return {action: 'deny'};
    });

    if (process.env.VITE_DEV_SERVER_URL) {
        window.loadURL(process.env.VITE_DEV_SERVER_URL);
    } else {
        window.loadFile(
            path.join(__dirname, '../dist/index.html')
        );
    }
}

app.whenReady().then(createWindow);

app.on('window-all-closed', () => {
    if (process.platform !== 'darwin') app.quit();
});
