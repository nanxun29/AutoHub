package dev.autohub.app;

import android.os.ParcelFileDescriptor;

interface IMaaIntervention {
    String isolatedNode();
    boolean holdStage(String stage);
    String open(String id, String configuration, in byte[] image);
    String poll(String id);
    boolean finish(String id, String actionId, boolean ok, boolean cancel);
    int testUser();
    @nullable ParcelFileDescriptor openTestApp(String pkg);
    @nullable ParcelFileDescriptor prepareInstall(String pkg, String config, in @nullable ParcelFileDescriptor asset);
    String aiStep(String payload, in byte[] image);
    String initialVars();
    String httpRequest(String payload);
    String sharedVar(String payload);
    void reportOutputs(String outputsJson);
}
