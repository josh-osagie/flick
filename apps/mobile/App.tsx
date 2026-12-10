import { useCallback, useEffect, useRef, useState } from "react";
import {
  ActivityIndicator,
  Modal,
  Platform,
  Pressable,
  SafeAreaView,
  ScrollView,
  StatusBar,
  StyleSheet,
  Switch,
  Text,
  View,
} from "react-native";
import {
  CameraView,
  useCameraPermissions,
  type BarcodeScanningResult,
} from "expo-camera";
import * as Clipboard from "expo-clipboard";
import {
  QrPairingPayloadSchema,
  type PairedPeer,
} from "@flick/protocol";
import {
  connectToPairedPeer,
  getPairedPeer,
  getSessionStatus,
  isFlickNativeAvailable,
  pairWithQrJson,
  sendClipboardText,
  setPaused,
  type SessionStatus,
} from "./modules/flick-native";

const VIOLET = "#7C3AED";
const VIOLET_SOFT = "#EDE9FE";
const VIOLET_INK = "#6D28D9";
const CHARCOAL = "#18181B";
const INK_MUTED = "#78716C";
const PAPER = "#FAF9F6";
const SURFACE = "#FFFFFF";
const BORDER_HAIRLINE = "#E7E5E4";
const MINT_SOFT = "#DCFCE7";
const MINT_DOT = "#16A34A";
const MINT_INK = "#15803D";
const AMBER_SOFT = "#FEF3C7";
const AMBER_DOT = "#D97706";
const AMBER_INK = "#B45309";
const DANGER_SOFT = "#FEE2E2";
const DANGER_INK = "#B91C1C";
const STONE_SOFT = "#F5F5F4";
const STONE_DOT = "#A8A29E";

type PairingPhase =
  | { kind: "idle" }
  | { kind: "pairing"; peerName: string }
  | { kind: "error"; message: string };

type FeedbackState = {
  tone: "info" | "success" | "error";
  text: string;
} | null;

function getDefaultDeviceName(): string {
  if (Platform.OS === "android") {
    const constants = Platform.constants as {
      Brand?: string;
      Model?: string;
    };
    const combined = [constants.Brand, constants.Model]
      .filter((part): part is string => Boolean(part && part.trim().length > 0))
      .join(" ")
      .trim();
    return combined || "Android Phone";
  }
  return "Mobile Device";
}

function extractErrorMessage(err: unknown): string {
  if (err instanceof Error && err.message.trim().length > 0) {
    return err.message;
  }
  return String(err || "Something went wrong");
}

export default function App() {
  const [pairedPeer, setPairedPeer] = useState<PairedPeer | null>(null);
  const [loadingPeer, setLoadingPeer] = useState(true);
  const [sessionStatus, setSessionStatus] = useState<SessionStatus>({
    status: "unpaired",
  });
  const [autoSync, setAutoSync] = useState(true);
  const [feedback, setFeedback] = useState<FeedbackState>(null);

  const [scannerOpen, setScannerOpen] = useState(false);
  const [pairingPhase, setPairingPhase] = useState<PairingPhase>({
    kind: "idle",
  });
  const [permission, requestPermission] = useCameraPermissions();
  const scanLockRef = useRef(false);

  const refreshSessionStatus = useCallback(async () => {
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      const next = await getSessionStatus();
      setSessionStatus(next);
    } catch {
      // Ignore transient status poll errors.
    }
  }, []);

  const loadPairedPeer = useCallback(async () => {
    setLoadingPeer(true);
    try {
      const peer = await getPairedPeer();
      setPairedPeer(peer);
      if (peer && isFlickNativeAvailable()) {
        await connectToPairedPeer();
        await refreshSessionStatus();
      } else {
        setSessionStatus({ status: peer ? "searching" : "unpaired" });
      }
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't load your saved PC. Try scanning the QR code again.",
      });
    } finally {
      setLoadingPeer(false);
    }
  }, [refreshSessionStatus]);

  useEffect(() => {
    void loadPairedPeer();
  }, [loadPairedPeer]);

  useEffect(() => {
    if (!pairedPeer || !isFlickNativeAvailable()) {
      return;
    }
    void refreshSessionStatus();
    const timer = setInterval(() => {
      void refreshSessionStatus();
    }, 1500);
    return () => clearInterval(timer);
  }, [pairedPeer, refreshSessionStatus]);

  useEffect(() => {
    if (!feedback || feedback.tone !== "success") {
      return;
    }
    const timer = setTimeout(() => {
      setFeedback((current) => (current?.tone === "success" ? null : current));
    }, 3500);
    return () => clearTimeout(timer);
  }, [feedback]);

  const handleOpenScanner = async () => {
    setFeedback(null);
    setPairingPhase({ kind: "idle" });
    scanLockRef.current = false;

    if (!permission?.granted) {
      const result = await requestPermission();
      if (!result.granted) {
        setFeedback({
          tone: "error",
          text: "Allow camera access so Flick can scan your PC's QR code.",
        });
        return;
      }
    }

    setScannerOpen(true);
  };

  const handleCloseScanner = () => {
    scanLockRef.current = false;
    setPairingPhase({ kind: "idle" });
    setScannerOpen(false);
  };

  const handleRetryScan = () => {
    scanLockRef.current = false;
    setPairingPhase({ kind: "idle" });
  };

  const handleBarcodeScanned = async (scan: BarcodeScanningResult) => {
    if (scanLockRef.current) return;
    scanLockRef.current = true;

    const rawData = scan.data?.trim() ?? "";
    if (!rawData) {
      setPairingPhase({
        kind: "error",
        message: "Couldn't read that QR code. Point at the Flick code on your PC.",
      });
      return;
    }

    let parsedJson: unknown;
    try {
      parsedJson = JSON.parse(rawData);
    } catch {
      setPairingPhase({
        kind: "error",
        message: "That isn't a Flick QR code. Open Flick on your PC to show the code.",
      });
      return;
    }

    const validated = QrPairingPayloadSchema.safeParse(parsedJson);
    if (!validated.success) {
      setPairingPhase({
        kind: "error",
        message: "This QR code isn't recognized by Flick. Generate a new one on your PC.",
      });
      return;
    }

    const payload = validated.data;
    if (Date.now() > payload.expiresAtMs) {
      setPairingPhase({
        kind: "error",
        message: "This QR code expired. Refresh it on your PC and try again.",
      });
      return;
    }

    setPairingPhase({
      kind: "pairing",
      peerName: payload.deviceName,
    });

    try {
      const result = await pairWithQrJson(rawData, getDefaultDeviceName());
      const persisted = await getPairedPeer();
      setPairedPeer(
        persisted ?? {
          deviceId: result.deviceId,
          deviceName: result.deviceName,
          platform: payload.platform,
          certFingerprint: result.certFingerprint,
          lastKnownIp: result.host || payload.ip,
          lastKnownPort: result.port || payload.port,
          pairedAtMs: Date.now(),
        },
      );
      setScannerOpen(false);
      setPairingPhase({ kind: "idle" });
      scanLockRef.current = false;
      setFeedback({
        tone: "success",
        text: `Connected to ${result.deviceName}!`,
      });
      if (isFlickNativeAvailable()) {
        try {
          await connectToPairedPeer();
          await refreshSessionStatus();
        } catch {
          // Background reconnect loop will retry automatically.
        }
      }
    } catch (err) {
      setPairingPhase({
        kind: "error",
        message: `Couldn't connect to ${payload.deviceName}. Make sure both devices are on the same Wi-Fi. (${extractErrorMessage(err)})`,
      });
    }
  };

  const handleSendCopiedText = async () => {
    if (!pairedPeer) {
      setFeedback({
        tone: "info",
        text: "Scan your PC's QR code first to start sending text.",
      });
      return;
    }

    if (!autoSync || sessionStatus.status === "paused") {
      setFeedback({
        tone: "info",
        text: "Auto-Sync is paused. Turn it back on to send copied text.",
      });
      return;
    }

    if (sessionStatus.status !== "connected") {
      setFeedback({
        tone: "info",
        text: `Still connecting to ${pairedPeer.deviceName}… Check that both devices are on the same Wi-Fi.`,
      });
      if (isFlickNativeAvailable()) {
        void connectToPairedPeer();
      }
      return;
    }

    try {
      const text = await Clipboard.getStringAsync();
      if (!text.trim()) {
        setFeedback({
          tone: "info",
          text: "Nothing copied yet — copy some text first.",
        });
        return;
      }

      const sent = await sendClipboardText(text);
      if (!sent) {
        setFeedback({
          tone: "info",
          text: `Already synced with ${pairedPeer.deviceName}.`,
        });
        return;
      }

      setFeedback({
        tone: "success",
        text: `Sent to ${pairedPeer.deviceName}!`,
      });
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't reach ${pairedPeer.deviceName}. Make sure both are on the same Wi-Fi.`,
      });
    }
  };

  const handleToggleAutoSync = async (nextValue: boolean) => {
    setAutoSync(nextValue);
    setFeedback(null);
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      await setPaused(!nextValue);
      await refreshSessionStatus();
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't update Auto-Sync right now.",
      });
    }
  };

  const effectiveStatus = loadingPeer
    ? "checking"
    : !pairedPeer
      ? "unpaired"
      : !autoSync || sessionStatus.status === "paused"
        ? "paused"
        : sessionStatus.status === "connected"
          ? "connected"
          : "searching";

  const statusLabel =
    effectiveStatus === "checking"
      ? "Checking…"
      : effectiveStatus === "connected"
        ? sessionStatus.latencyMs !== undefined
          ? `Connected · ${Math.round(sessionStatus.latencyMs)}ms`
          : "Connected"
        : effectiveStatus === "paused"
          ? "Paused"
          : effectiveStatus === "searching"
            ? "Connecting…"
            : "Not paired";

  const statusPillStyle =
    effectiveStatus === "connected"
      ? styles.statusPillConnected
      : effectiveStatus === "searching"
        ? styles.statusPillConnecting
        : effectiveStatus === "paused"
          ? styles.statusPillPaused
          : styles.statusPillNeutral;

  const statusDotStyle =
    effectiveStatus === "connected"
      ? styles.statusDotConnected
      : effectiveStatus === "searching"
        ? styles.statusDotConnecting
        : effectiveStatus === "paused"
          ? styles.statusDotPaused
          : styles.statusDotNeutral;

  const statusTextStyle =
    effectiveStatus === "connected"
      ? styles.statusTextConnected
      : effectiveStatus === "searching"
        ? styles.statusTextConnecting
        : effectiveStatus === "paused"
          ? styles.statusTextPaused
          : styles.statusTextNeutral;

  return (
    <SafeAreaView style={styles.safeArea}>
      <StatusBar barStyle="dark-content" backgroundColor={PAPER} />
      <ScrollView
        contentContainerStyle={styles.container}
        keyboardShouldPersistTaps="handled"
        showsVerticalScrollIndicator={false}
      >
        {/* Clean Single-Line Header */}
        <View style={styles.header}>
          <View style={styles.brandRow}>
            <View style={styles.brandIcon}>
              <Text style={styles.brandIconText}>⚡</Text>
            </View>
            <Text style={styles.brandName} numberOfLines={1}>
              Flick
            </Text>
          </View>

          <View style={[styles.statusPill, statusPillStyle]}>
            <View style={[styles.statusDot, statusDotStyle]} />
            <Text style={[styles.statusText, statusTextStyle]} numberOfLines={1}>
              {statusLabel}
            </Text>
          </View>
        </View>

        {!isFlickNativeAvailable() && (
          <View style={styles.noticeCard}>
            <Text style={styles.noticeTitle}>Preview build needed</Text>
            <Text style={styles.noticeBody}>
              Install the Android preview app to connect with your PC over Wi-Fi.
            </Text>
          </View>
        )}

        {/* Calm, Spacious Main Card */}
        <View style={styles.mainCard}>
          {loadingPeer ? (
            <View style={styles.loadingState}>
              <ActivityIndicator color={VIOLET} />
              <Text style={styles.loadingText}>Checking connection…</Text>
            </View>
          ) : pairedPeer ? (
            <View style={styles.pairedContent}>
              <View style={styles.peerHeader}>
                <Text style={styles.eyebrow}>CONNECTED PC</Text>
                <Text style={styles.peerName} numberOfLines={1}>
                  {pairedPeer.deviceName}
                </Text>
              </View>

              <View style={styles.actionBlock}>
                <Pressable
                  style={({ pressed }) => [
                    styles.primaryButton,
                    pressed && styles.primaryButtonPressed,
                  ]}
                  onPress={handleSendCopiedText}
                >
                  <Text style={styles.primaryButtonLabel}>Send Copied Text</Text>
                </Pressable>
                <Text style={styles.helperText}>
                  Sends your latest copied text straight to {pairedPeer.deviceName}
                </Text>
              </View>

              {feedback && (
                <View
                  style={[
                    styles.toast,
                    feedback.tone === "success" && styles.toastSuccess,
                    feedback.tone === "error" && styles.toastError,
                    feedback.tone === "info" && styles.toastInfo,
                  ]}
                >
                  <Text
                    style={[
                      styles.toastText,
                      feedback.tone === "success" && styles.toastTextSuccess,
                      feedback.tone === "error" && styles.toastTextError,
                    ]}
                  >
                    {feedback.text}
                  </Text>
                  <Pressable onPress={() => setFeedback(null)} hitSlop={8}>
                    <Text style={styles.toastDismiss}>✕</Text>
                  </Pressable>
                </View>
              )}
            </View>
          ) : (
            <View style={styles.emptyContent}>
              <View style={styles.emptyIconCircle}>
                <Text style={styles.emptyIconText}>⚡</Text>
              </View>
              <Text style={styles.emptyTitle}>Connect your Windows PC</Text>
              <Text style={styles.emptySubtitle}>
                Open Flick on your PC and scan the QR code to share copied text between your devices.
              </Text>

              <Pressable
                style={({ pressed }) => [
                  styles.primaryButton,
                  styles.fullWidthButton,
                  pressed && styles.primaryButtonPressed,
                ]}
                onPress={handleOpenScanner}
              >
                <Text style={styles.primaryButtonLabel}>Scan PC QR Code</Text>
              </Pressable>

              {feedback && (
                <View
                  style={[
                    styles.toast,
                    styles.fullWidthToast,
                    feedback.tone === "error"
                      ? styles.toastError
                      : styles.toastInfo,
                  ]}
                >
                  <Text
                    style={[
                      styles.toastText,
                      feedback.tone === "error" && styles.toastTextError,
                    ]}
                  >
                    {feedback.text}
                  </Text>
                  <Pressable onPress={() => setFeedback(null)} hitSlop={8}>
                    <Text style={styles.toastDismiss}>✕</Text>
                  </Pressable>
                </View>
              )}
            </View>
          )}
        </View>

        {/* Simple Auto-Sync Row */}
        {pairedPeer && (
          <View style={styles.syncRow}>
            <View style={styles.syncCopy}>
              <Text style={styles.syncTitle}>Auto-Sync</Text>
              <Text style={styles.syncSubtitle}>
                {autoSync
                  ? "Sync copied text automatically"
                  : "Paused — tap to turn back on"}
              </Text>
            </View>
            <Switch
              value={autoSync}
              onValueChange={(nextValue) => {
                void handleToggleAutoSync(nextValue);
              }}
              trackColor={{ false: "#D6D3D1", true: VIOLET_SOFT }}
              thumbColor={autoSync ? VIOLET : "#A8A29E"}
            />
          </View>
        )}

        {/* Subtle Footer Action */}
        {pairedPeer && (
          <View style={styles.footer}>
            <Pressable
              style={({ pressed }) => [
                styles.footerLinkButton,
                pressed && styles.footerLinkPressed,
              ]}
              onPress={handleOpenScanner}
            >
              <Text style={styles.footerLinkText}>Switch PC / Scan new QR</Text>
            </Pressable>
            <Text style={styles.footerMeta}>
              {pairedPeer.deviceName} · Wi-Fi
            </Text>
          </View>
        )}
      </ScrollView>

      {/* Full-Screen QR Scanner Modal */}
      <Modal
        visible={scannerOpen}
        animationType="slide"
        presentationStyle="fullScreen"
        onRequestClose={handleCloseScanner}
      >
        <SafeAreaView style={styles.scannerRoot}>
          <StatusBar barStyle="light-content" backgroundColor={CHARCOAL} />

          <View style={styles.scannerTopBar}>
            <View style={styles.scannerHeaderCopy}>
              <Text style={styles.scannerTitle}>Scan PC QR Code</Text>
              <Text style={styles.scannerSubtitle}>
                Keep both devices on the same Wi-Fi
              </Text>
            </View>
            <Pressable style={styles.closeButton} onPress={handleCloseScanner}>
              <Text style={styles.closeButtonText}>Close</Text>
            </Pressable>
          </View>

          <View style={styles.cameraContainer}>
            <CameraView
              style={StyleSheet.absoluteFillObject}
              facing="back"
              barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
              onBarcodeScanned={
                pairingPhase.kind === "idle" ? handleBarcodeScanned : undefined
              }
            />

            <View pointerEvents="none" style={styles.reticleOverlay}>
              <View style={styles.reticleFrame}>
                <View style={[styles.corner, styles.cornerTL]} />
                <View style={[styles.corner, styles.cornerTR]} />
                <View style={[styles.corner, styles.cornerBL]} />
                <View style={[styles.corner, styles.cornerBR]} />
              </View>
            </View>

            {pairingPhase.kind === "pairing" && (
              <View style={styles.scannerOverlaySheet}>
                <ActivityIndicator size="large" color={VIOLET} />
                <Text style={styles.overlayTitle}>
                  Connecting to {pairingPhase.peerName}…
                </Text>
                <Text style={styles.overlayBody}>
                  Setting up a secure local connection
                </Text>
              </View>
            )}

            {pairingPhase.kind === "error" && (
              <View style={styles.scannerOverlaySheet}>
                <Text style={styles.overlayErrorTitle}>Couldn't connect</Text>
                <Text style={styles.overlayBody}>{pairingPhase.message}</Text>
                <Pressable
                  style={styles.retryButton}
                  onPress={handleRetryScan}
                >
                  <Text style={styles.retryButtonText}>Scan Again</Text>
                </Pressable>
              </View>
            )}
          </View>
        </SafeAreaView>
      </Modal>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: {
    flex: 1,
    backgroundColor: PAPER,
  },
  container: {
    flexGrow: 1,
    paddingHorizontal: 20,
    paddingTop: Platform.OS === "android" ? 16 : 8,
    paddingBottom: 32,
    gap: 16,
  },
  header: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    paddingVertical: 4,
  },
  brandRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
    flexShrink: 1,
  },
  brandIcon: {
    width: 38,
    height: 38,
    borderRadius: 12,
    backgroundColor: VIOLET,
    alignItems: "center",
    justifyContent: "center",
    shadowColor: VIOLET,
    shadowOpacity: 0.22,
    shadowRadius: 8,
    shadowOffset: { width: 0, height: 3 },
    elevation: 2,
  },
  brandIconText: {
    fontSize: 18,
    color: "#FFFFFF",
  },
  brandName: {
    fontSize: 22,
    fontWeight: "800",
    color: CHARCOAL,
    letterSpacing: -0.5,
  },
  statusPill: {
    flexShrink: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
    paddingHorizontal: 12,
    paddingVertical: 6,
    borderRadius: 999,
  },
  statusPillConnected: {
    backgroundColor: MINT_SOFT,
  },
  statusPillConnecting: {
    backgroundColor: VIOLET_SOFT,
  },
  statusPillPaused: {
    backgroundColor: AMBER_SOFT,
  },
  statusPillNeutral: {
    backgroundColor: STONE_SOFT,
  },
  statusDot: {
    width: 7,
    height: 7,
    borderRadius: 999,
  },
  statusDotConnected: {
    backgroundColor: MINT_DOT,
  },
  statusDotConnecting: {
    backgroundColor: VIOLET,
  },
  statusDotPaused: {
    backgroundColor: AMBER_DOT,
  },
  statusDotNeutral: {
    backgroundColor: STONE_DOT,
  },
  statusText: {
    fontSize: 12,
    fontWeight: "700",
  },
  statusTextConnected: {
    color: MINT_INK,
  },
  statusTextConnecting: {
    color: VIOLET_INK,
  },
  statusTextPaused: {
    color: AMBER_INK,
  },
  statusTextNeutral: {
    color: INK_MUTED,
  },
  noticeCard: {
    backgroundColor: VIOLET_SOFT,
    borderRadius: 16,
    paddingHorizontal: 16,
    paddingVertical: 12,
    gap: 2,
  },
  noticeTitle: {
    fontSize: 13,
    fontWeight: "700",
    color: VIOLET_INK,
  },
  noticeBody: {
    fontSize: 12,
    color: CHARCOAL,
    lineHeight: 17,
  },
  mainCard: {
    backgroundColor: SURFACE,
    borderRadius: 24,
    borderWidth: 1,
    borderColor: BORDER_HAIRLINE,
    padding: 24,
    shadowColor: "#18181B",
    shadowOpacity: 0.05,
    shadowRadius: 14,
    shadowOffset: { width: 0, height: 4 },
    elevation: 2,
  },
  loadingState: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 10,
    paddingVertical: 20,
  },
  loadingText: {
    fontSize: 14,
    color: INK_MUTED,
    fontWeight: "500",
  },
  pairedContent: {
    gap: 20,
  },
  peerHeader: {
    gap: 4,
  },
  eyebrow: {
    fontSize: 11,
    fontWeight: "700",
    letterSpacing: 1.1,
    color: INK_MUTED,
  },
  peerName: {
    fontSize: 28,
    fontWeight: "800",
    color: CHARCOAL,
    letterSpacing: -0.6,
  },
  actionBlock: {
    gap: 10,
  },
  primaryButton: {
    backgroundColor: VIOLET,
    borderRadius: 16,
    paddingVertical: 16,
    paddingHorizontal: 20,
    alignItems: "center",
    justifyContent: "center",
    shadowColor: VIOLET,
    shadowOpacity: 0.25,
    shadowRadius: 10,
    shadowOffset: { width: 0, height: 4 },
    elevation: 3,
  },
  primaryButtonPressed: {
    opacity: 0.9,
    transform: [{ scale: 0.985 }],
  },
  primaryButtonLabel: {
    fontSize: 16,
    fontWeight: "700",
    color: "#FFFFFF",
    letterSpacing: -0.2,
  },
  helperText: {
    fontSize: 13,
    color: INK_MUTED,
    textAlign: "center",
    lineHeight: 18,
  },
  toast: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
    borderRadius: 12,
    paddingHorizontal: 14,
    paddingVertical: 10,
  },
  toastSuccess: {
    backgroundColor: MINT_SOFT,
  },
  toastError: {
    backgroundColor: DANGER_SOFT,
  },
  toastInfo: {
    backgroundColor: STONE_SOFT,
  },
  toastText: {
    flex: 1,
    fontSize: 13,
    fontWeight: "600",
    color: CHARCOAL,
    lineHeight: 18,
  },
  toastTextSuccess: {
    color: MINT_INK,
  },
  toastTextError: {
    color: DANGER_INK,
  },
  toastDismiss: {
    fontSize: 13,
    fontWeight: "700",
    color: INK_MUTED,
  },
  emptyContent: {
    alignItems: "center",
    paddingVertical: 12,
    gap: 12,
  },
  emptyIconCircle: {
    width: 56,
    height: 56,
    borderRadius: 28,
    backgroundColor: VIOLET_SOFT,
    alignItems: "center",
    justifyContent: "center",
    marginBottom: 4,
  },
  emptyIconText: {
    fontSize: 26,
  },
  emptyTitle: {
    fontSize: 22,
    fontWeight: "800",
    color: CHARCOAL,
    textAlign: "center",
    letterSpacing: -0.4,
  },
  emptySubtitle: {
    fontSize: 14,
    color: INK_MUTED,
    textAlign: "center",
    lineHeight: 20,
    marginBottom: 6,
  },
  fullWidthButton: {
    alignSelf: "stretch",
  },
  fullWidthToast: {
    alignSelf: "stretch",
  },
  syncRow: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    backgroundColor: SURFACE,
    borderRadius: 20,
    borderWidth: 1,
    borderColor: BORDER_HAIRLINE,
    paddingHorizontal: 20,
    paddingVertical: 16,
    shadowColor: "#18181B",
    shadowOpacity: 0.03,
    shadowRadius: 8,
    shadowOffset: { width: 0, height: 2 },
    elevation: 1,
  },
  syncCopy: {
    flex: 1,
    gap: 2,
  },
  syncTitle: {
    fontSize: 15,
    fontWeight: "700",
    color: CHARCOAL,
  },
  syncSubtitle: {
    fontSize: 13,
    color: INK_MUTED,
  },
  footer: {
    alignItems: "center",
    paddingTop: 8,
    gap: 6,
  },
  footerLinkButton: {
    paddingHorizontal: 14,
    paddingVertical: 8,
    borderRadius: 999,
  },
  footerLinkPressed: {
    backgroundColor: STONE_SOFT,
  },
  footerLinkText: {
    fontSize: 14,
    fontWeight: "600",
    color: VIOLET,
  },
  footerMeta: {
    fontSize: 12,
    color: INK_MUTED,
  },
  scannerRoot: {
    flex: 1,
    backgroundColor: CHARCOAL,
  },
  scannerTopBar: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    paddingHorizontal: 20,
    paddingTop: Platform.OS === "android" ? 16 : 12,
    paddingBottom: 16,
    backgroundColor: CHARCOAL,
  },
  scannerHeaderCopy: {
    flex: 1,
  },
  scannerTitle: {
    fontSize: 20,
    fontWeight: "800",
    color: PAPER,
  },
  scannerSubtitle: {
    fontSize: 13,
    color: "#A1A1AA",
    marginTop: 2,
  },
  closeButton: {
    flexShrink: 0,
    backgroundColor: "#27272A",
    borderRadius: 999,
    paddingHorizontal: 16,
    paddingVertical: 8,
  },
  closeButtonText: {
    fontSize: 13,
    fontWeight: "700",
    color: PAPER,
  },
  cameraContainer: {
    flex: 1,
    overflow: "hidden",
    borderTopLeftRadius: 24,
    borderTopRightRadius: 24,
    backgroundColor: "#000000",
  },
  reticleOverlay: {
    ...StyleSheet.absoluteFillObject,
    alignItems: "center",
    justifyContent: "center",
  },
  reticleFrame: {
    width: 240,
    height: 240,
    position: "relative",
  },
  corner: {
    position: "absolute",
    width: 34,
    height: 34,
    borderColor: VIOLET,
  },
  cornerTL: {
    top: 0,
    left: 0,
    borderTopWidth: 4,
    borderLeftWidth: 4,
    borderTopLeftRadius: 14,
  },
  cornerTR: {
    top: 0,
    right: 0,
    borderTopWidth: 4,
    borderRightWidth: 4,
    borderTopRightRadius: 14,
  },
  cornerBL: {
    bottom: 0,
    left: 0,
    borderBottomWidth: 4,
    borderLeftWidth: 4,
    borderBottomLeftRadius: 14,
  },
  cornerBR: {
    bottom: 0,
    right: 0,
    borderBottomWidth: 4,
    borderRightWidth: 4,
    borderBottomRightRadius: 14,
  },
  scannerOverlaySheet: {
    position: "absolute",
    left: 20,
    right: 20,
    bottom: 28,
    backgroundColor: CHARCOAL,
    borderWidth: 1,
    borderColor: "#3F3F46",
    borderRadius: 20,
    padding: 20,
    alignItems: "center",
    gap: 8,
  },
  overlayTitle: {
    fontSize: 16,
    fontWeight: "700",
    color: PAPER,
    textAlign: "center",
  },
  overlayErrorTitle: {
    fontSize: 16,
    fontWeight: "700",
    color: "#FCA5A5",
    textAlign: "center",
  },
  overlayBody: {
    fontSize: 13,
    color: "#D4D4D8",
    textAlign: "center",
    lineHeight: 19,
  },
  retryButton: {
    marginTop: 6,
    backgroundColor: VIOLET,
    borderRadius: 999,
    paddingHorizontal: 22,
    paddingVertical: 10,
  },
  retryButtonText: {
    fontSize: 14,
    fontWeight: "700",
    color: "#FFFFFF",
  },
});
