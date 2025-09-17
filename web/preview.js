class ImagePreview {
    constructor() {
        this.currentImage = null;
        this.init();
    }

    async init() {
        await this.loadCurrentImage();
        this.setupPreviewUpdates();
    }

    async loadCurrentImage() {
        try {
            const response = await fetch('/api/status');
            const status = await response.json();
            
            if (status.current_image && status.current_image !== this.currentImage) {
                this.currentImage = status.current_image;
                this.updatePreview(status);
            }
        } catch (error) {
            console.error('Ошибка загрузки превью:', error);
        }
    }

    updatePreview(status) {
        // Здесь можно добавить логику для отображения превью
        // Например, создать элемент изображения если нужно
        console.log('Текущее изображение:', status.current_image);
    }

    setupPreviewUpdates() {
        setInterval(() => {
            this.loadCurrentImage();
        }, 3000);
    }
}

// Инициализация превью когда нужно
// new ImagePreview();