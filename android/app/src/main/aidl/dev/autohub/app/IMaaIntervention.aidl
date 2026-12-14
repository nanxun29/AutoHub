package dev.autohub.app;

interface IMaaIntervention {
    String isolatedNode();
    boolean holdStage(String stage);
    String open(String id, String configuration, in byte[] image);
    String poll(String id);
    boolean finish(String id, String actionId, boolean ok, boolean cancel);
}
