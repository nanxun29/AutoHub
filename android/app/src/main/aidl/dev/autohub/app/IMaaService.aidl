package dev.autohub.app;

import android.os.ParcelFileDescriptor;
import android.content.res.AssetFileDescriptor;
import dev.autohub.app.IMaaProgress;
import dev.autohub.app.IMaaIntervention;

interface IMaaService {
    void destroy() = 16777114;
    String execute(in ParcelFileDescriptor archive, in AssetFileDescriptor ocr, String entry, String libraryDirectory, String labelComment, IMaaProgress progress, IMaaIntervention intervention) = 1;
    void stop() = 2;
    String screenshot(in ParcelFileDescriptor output) = 3;
    String preview(in ParcelFileDescriptor output) = 4;
    String widgetSnapshot(in ParcelFileDescriptor output) = 5;
    String ocrSnapshot(in ParcelFileDescriptor output, in AssetFileDescriptor ocr, String libraryDirectory) = 6;
    String remoteAction(String payloadJson) = 7;
    String localSteps(String target) = 8;
    void cancelRemoteAction(String id) = 9;
    void setPythonDirectory(String dir) = 10;
}
