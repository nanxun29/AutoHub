package dev.autohub.app;

import android.os.ParcelFileDescriptor;
import android.content.res.AssetFileDescriptor;
import dev.autohub.app.IMaaProgress;

interface IMaaService {
    void destroy() = 16777114;
    String execute(in ParcelFileDescriptor archive, in AssetFileDescriptor ocr, String entry, String libraryDirectory, String labelComment, IMaaProgress progress) = 1;
    void stop() = 2;
    String screenshot(in ParcelFileDescriptor output) = 3;
}
