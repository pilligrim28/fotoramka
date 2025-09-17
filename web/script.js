class PhotoFrameApp {
    constructor() {
        this.statusInterval = null;
        this.currentImage = null;
        this.init();
    }

    async init() {
        await this.loadConfig();
        await this.loadStatus();
        await this.loadPhotos();
        this.setupEventListeners();
        this.startStatusUpdates();
    }

    async loadConfig() {
        try {
            const response = await fetch('/config');
            const config = await response.json();
            
            this.updateForm(config);
        } catch (error) {
            this.showStatus('Ошибка загрузки конфигурации', 'error');
        }
    }

    async loadStatus() {
        try {
            const response = await fetch('/api/status');
            const status = await response.json();
            
            this.updateStatusDisplay(status);
        } catch (error) {
            console.error('Ошибка загрузки статуса:', error);
        }
    }

    async loadPhotos() {
        try {
            const response = await fetch('/api/photos');
            const photos = await response.json();
            
            this.updatePhotoList(photos);
        } catch (error) {
            this.showStatus('Ошибка загрузки списка фото', 'error');
        }
    }

    updateForm(config) {
        const form = document.getElementById('configForm');
        form.slide_delay.value = config.slide_delay;
        form.show_info.checked = config.show_info;
        form.auto_update.checked = config.auto_update;
        form.remote_source.value = config.remote_source || '';
        form.shuffle.checked = config.shuffle;
        form.pause_on_start.checked = config.pause_on_start;
        form.display_mode.value = config.display_mode;
        
        this.toggleRemoteSourceField(config.auto_update);
    }

    updateStatusDisplay(status) {
        const statusElement = document.getElementById('currentStatus');
        const playPauseBtn = document.getElementById('playPauseBtn');
        const shuffleBtn = document.getElementById('shuffleBtn');
        const photoCount = document.getElementById('photoCount');
        const memoryUsage = document.getElementById('memoryUsage');

        if (statusElement) {
            statusElement.innerHTML = `
                <div>📷 ${status.current_image}</div>
                <div>${status.current_index + 1}/${status.total_images}</div>
                <div>${status.is_playing ? '▶️ Воспроизведение' : '⏸️ Пауза'}</div>
                <div>⏱️ ${Math.round(status.time_remaining)}с до смены</div>
                ${status.is_shuffled ? '<div>🔀 Перемешано</div>' : ''}
            `;
        }

        if (playPauseBtn) {
            playPauseBtn.textContent = status.is_playing ? '⏸️' : '▶️';
        }

        if (shuffleBtn) {
            shuffleBtn.style.opacity = status.is_shuffled ? '1' : '0.5';
        }

        if (photoCount) {
            photoCount.textContent = `${status.total_images} фото`;
        }

        if (memoryUsage) {
            memoryUsage.textContent = `${status.memory_usage_mb.toFixed(1)} MB`;
        }
    }

    updatePhotoList(photos) {
        const photoList = document.getElementById('photoList');
        photoList.innerHTML = '';
        
        if (photos.length === 0) {
            photoList.innerHTML = '<p class="status warning">Нет загруженных фото</p>';
            return;
        }
        
        photos.forEach(photo => {
            const item = document.createElement('div');
            item.className = 'photo-list-item';
            item.textContent = photo;
            photoList.appendChild(item);
        });
    }

    setupEventListeners() {
        document.getElementById('configForm').addEventListener('submit', (e) => {
            this.handleConfigSubmit(e);
        });

        document.getElementById('uploadForm').addEventListener('submit', (e) => {
            this.handleUploadSubmit(e);
        });

        document.getElementById('autoUpdate').addEventListener('change', (e) => {
            this.toggleRemoteSourceField(e.target.checked);
        });

        document.getElementById('playPauseBtn').addEventListener('click', () => {
            this.togglePlayPause();
        });

        document.getElementById('prevBtn').addEventListener('click', () => {
            this.prevImage();
        });

        document.getElementById('nextBtn').addEventListener('click', () => {
            this.nextImage();
        });

        document.getElementById('shuffleBtn').addEventListener('click', () => {
            this.toggleShuffle();
        });
    }

    toggleRemoteSourceField(show) {
        const remoteSourceGroup = document.getElementById('remoteSourceGroup');
        if (remoteSourceGroup) {
            remoteSourceGroup.style.display = show ? 'block' : 'none';
        }
    }

    async handleConfigSubmit(e) {
        e.preventDefault();
        
        const formData = new FormData(e.target);
        const config = {
            slide_delay: parseInt(formData.get('slide_delay')),
            show_info: formData.get('show_info') === 'on',
            auto_update: formData.get('auto_update') === 'on',
            remote_source: formData.get('remote_source') || '',
            shuffle: formData.get('shuffle') === 'on',
            pause_on_start: formData.get('pause_on_start') === 'on',
            display_mode: parseInt(formData.get('display_mode'))
        };

        try {
            const response = await fetch('/config', {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json'
                },
                body: JSON.stringify(config)
            });

            if (response.ok) {
                this.showStatus('Настройки сохранены успешно!', 'success');
                await this.loadConfig();
            } else {
                throw new Error('Ошибка сервера');
            }
        } catch (error) {
            this.showStatus('Ошибка сохранения настроек', 'error');
        }
    }

    async handleUploadSubmit(e) {
        e.preventDefault();
        
        const formData = new FormData(e.target);
        const fileInput = e.target.querySelector('input[type="file"]');
        
        if (!fileInput.files[0]) {
            this.showStatus('Выберите файл для загрузки', 'error');
            return;
        }

        try {
            const response = await fetch('/upload', {
                method: 'POST',
                body: formData
            });

            const result = await response.text();
            
            if (response.ok) {
                this.showStatus('Файл успешно загружен!', 'success');
                fileInput.value = '';
                await this.loadPhotos();
                await this.loadStatus();
            } else {
                throw new Error(result);
            }
        } catch (error) {
            this.showStatus('Ошибка загрузки файла', 'error');
        }
    }

    async togglePlayPause() {
        try {
            const endpoint = document.getElementById('playPauseBtn').textContent === '▶️' ? '/api/control/play' : '/api/control/pause';
            const response = await fetch(endpoint, { method: 'POST' });
            
            if (response.ok) {
                await this.loadStatus();
            }
        } catch (error) {
            this.showStatus('Ошибка управления воспроизведением', 'error');
        }
    }

    async nextImage() {
        try {
            await fetch('/api/control/next', { method: 'POST' });
            await this.loadStatus();
        } catch (error) {
            this.showStatus('Ошибка переключения фото', 'error');
        }
    }

    async prevImage() {
        try {
            await fetch('/api/control/prev', { method: 'POST' });
            await this.loadStatus();
        } catch (error) {
            this.showStatus('Ошибка переключения фото', 'error');
        }
    }

    async toggleShuffle() {
        try {
            const response = await fetch('/api/control/shuffle', { method: 'POST' });
            const result = await response.json();
            
            if (response.ok) {
                this.showStatus(result.shuffle ? 'Перемешивание включено' : 'Перемешивание выключено', 'success');
                await this.loadStatus();
            }
        } catch (error) {
            this.showStatus('Ошибка переключения перемешивания', 'error');
        }
    }

    startStatusUpdates() {
        this.statusInterval = setInterval(async () => {
            await this.loadStatus();
        }, 2000);
    }

    showStatus(message, type) {
        const statusBar = document.getElementById('statusBar');
        const status = document.createElement('div');
        status.className = `status ${type}`;
        status.textContent = message;
        
        statusBar.appendChild(status);
        
        setTimeout(() => {
            status.remove();
        }, 5000);
    }

    destroy() {
        if (this.statusInterval) {
            clearInterval(this.statusInterval);
        }
    }
}

document.addEventListener('DOMContentLoaded', () => {
    window.photoFrameApp = new PhotoFrameApp();
});

// Горячие клавиши
document.addEventListener('keydown', async (e) => {
    if (e.code === 'Space') {
        e.preventDefault();
        await window.photoFrameApp?.togglePlayPause();
    } else if (e.code === 'ArrowRight') {
        await window.photoFrameApp?.nextImage();
    } else if (e.code === 'ArrowLeft') {
        await window.photoFrameApp?.prevImage();
    } else if (e.code === 'KeyS') {
        await window.photoFrameApp?.toggleShuffle();
    }
});