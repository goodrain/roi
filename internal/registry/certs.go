package registry

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/rainbond/rainbond-offline-installer/pkg/logger"
	"github.com/rainbond/rainbond-offline-installer/pkg/scope"
)

const (
	CertValidityDays = 3650 // 10 years
	KeySize          = 2048
)

// CertManager handles certificate generation and distribution
type CertManager struct {
	workDir     string
	registryIPs []string
	hostnames   []string
}

// NewCertManager creates a new certificate manager
func NewCertManager(workDir string, registryIPs, hostnames []string) *CertManager {
	return &CertManager{
		workDir:     workDir,
		registryIPs: registryIPs,
		hostnames:   hostnames,
	}
}

// GenerateCertificates generates CA and server certificates
func (cm *CertManager) GenerateCertificates() error {
	logger.Log.Info("Generating Harbor certificates...")

	certDir := filepath.Join(cm.workDir, "certs")
	if err := os.MkdirAll(certDir, 0755); err != nil {
		return fmt.Errorf("failed to create cert directory: %w", err)
	}

	// Generate CA certificate
	caCert, caKey, err := cm.generateCA()
	if err != nil {
		return fmt.Errorf("failed to generate CA certificate: %w", err)
	}

	// Save CA certificate and key
	if err := cm.saveCert(filepath.Join(certDir, "ca.crt"), caCert); err != nil {
		return err
	}
	if err := cm.saveKey(filepath.Join(certDir, "ca.key"), caKey); err != nil {
		return err
	}

	// Generate server certificate
	serverCert, serverKey, err := cm.generateServerCert(caCert, caKey)
	if err != nil {
		return fmt.Errorf("failed to generate server certificate: %w", err)
	}

	// Save server certificate and key
	if err := cm.saveCert(filepath.Join(certDir, "server.crt"), serverCert); err != nil {
		return err
	}
	if err := cm.saveKey(filepath.Join(certDir, "server.key"), serverKey); err != nil {
		return err
	}

	logger.Log.Infof("✓ Certificates generated in %s", certDir)
	return nil
}

// generateCA generates a CA certificate and private key
func (cm *CertManager) generateCA() (*x509.Certificate, *rsa.PrivateKey, error) {
	// Generate CA private key
	caKey, err := rsa.GenerateKey(rand.Reader, KeySize)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate CA key: %w", err)
	}

	// Generate CA certificate
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(2024),
		Subject: pkix.Name{
			CommonName:   "Harbor Root CA",
			Organization: []string{"Harbor"},
			Country:      []string{"CN"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().AddDate(0, 0, CertValidityDays),
		IsCA:                  true,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}

	// Self-sign the CA certificate
	caBytes, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create CA certificate: %w", err)
	}

	// Parse the certificate
	caCert, err := x509.ParseCertificate(caBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse CA certificate: %w", err)
	}

	return caCert, caKey, nil
}

// generateServerCert generates a server certificate signed by CA
func (cm *CertManager) generateServerCert(caCert *x509.Certificate, caKey *rsa.PrivateKey) (*x509.Certificate, *rsa.PrivateKey, error) {
	// Generate server private key
	serverKey, err := rsa.GenerateKey(rand.Reader, KeySize)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate server key: %w", err)
	}

	// Build SANs (Subject Alternative Names)
	var ips []net.IP
	var dnsNames []string

	// Add registry IPs
	for _, ipStr := range cm.registryIPs {
		if ip := net.ParseIP(ipStr); ip != nil {
			ips = append(ips, ip)
		}
	}

	// Add hostnames
	dnsNames = append(dnsNames, cm.hostnames...)

	// Generate server certificate
	serverCertTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2025),
		Subject: pkix.Name{
			CommonName:   "Harbor Registry",
			Organization: []string{"Harbor"},
			Country:      []string{"CN"},
		},
		IPAddresses:  ips,
		DNSNames:     dnsNames,
		NotBefore:    time.Now(),
		NotAfter:     time.Now().AddDate(0, 0, CertValidityDays),
		SubjectKeyId: []byte{1, 2, 3, 4, 6},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}

	// Sign the server certificate with CA
	serverCertBytes, err := x509.CreateCertificate(rand.Reader, serverCertTemplate, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create server certificate: %w", err)
	}

	// Parse the certificate
	serverCert, err := x509.ParseCertificate(serverCertBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse server certificate: %w", err)
	}

	return serverCert, serverKey, nil
}

// saveCert saves a certificate to file in PEM format
func (cm *CertManager) saveCert(path string, cert *x509.Certificate) error {
	certOut, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create certificate file %s: %w", path, err)
	}
	defer certOut.Close()

	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}); err != nil {
		return fmt.Errorf("failed to write certificate to %s: %w", path, err)
	}

	return nil
}

// saveKey saves a private key to file in PEM format
func (cm *CertManager) saveKey(path string, key *rsa.PrivateKey) error {
	keyOut, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("failed to create key file %s: %w", path, err)
	}
	defer keyOut.Close()

	privBytes := x509.MarshalPKCS1PrivateKey(key)
	if err := pem.Encode(keyOut, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: privBytes}); err != nil {
		return fmt.Errorf("failed to write key to %s: %w", path, err)
	}

	return nil
}

// SyncCertsToNode syncs certificates to a registry node
func (cm *CertManager) SyncCertsToNode(conn scope.SSHConnection, hostname string) error {
	logger.Log.Infof("Syncing certificates to %s...", hostname)

	certDir := filepath.Join(cm.workDir, "certs")
	remoteCertDir := "/etc/ssl/registry/ssl"

	// Create remote cert directory
	if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", remoteCertDir)); err != nil {
		return fmt.Errorf("failed to create remote cert directory: %w", err)
	}

	// Copy CA certificate
	localCAPath := filepath.Join(certDir, "ca.crt")
	remoteCAPath := filepath.Join(remoteCertDir, "ca.crt")
	if err := conn.Upload(localCAPath, remoteCAPath); err != nil {
		return fmt.Errorf("failed to copy CA certificate: %w", err)
	}

	// Copy server certificate
	localCertPath := filepath.Join(certDir, "server.crt")
	remoteCertPath := filepath.Join(remoteCertDir, hostname+".crt")
	if err := conn.Upload(localCertPath, remoteCertPath); err != nil {
		return fmt.Errorf("failed to copy server certificate: %w", err)
	}

	// Copy server key
	localKeyPath := filepath.Join(certDir, "server.key")
	remoteKeyPath := filepath.Join(remoteCertDir, hostname+".key")
	if err := conn.Upload(localKeyPath, remoteKeyPath); err != nil {
		return fmt.Errorf("failed to copy server key: %w", err)
	}

	logger.Log.Infof("✓ Certificates synced to %s", hostname)
	return nil
}

// SyncCertsToAllNodes syncs certificates to all cluster nodes for Docker/containerd
func (cm *CertManager) SyncCertsToAllNodes(conn scope.SSHConnection, hostname, registryDomain string) error {
	logger.Log.Infof("Syncing registry certificates to node %s...", hostname)

	certDir := filepath.Join(cm.workDir, "certs")

	// For Docker: /etc/docker/certs.d/<registry-domain>/
	dockerCertDir := fmt.Sprintf("/etc/docker/certs.d/%s", registryDomain)
	if _, _, err := conn.RunCommand(fmt.Sprintf("mkdir -p %s", dockerCertDir)); err != nil {
		return fmt.Errorf("failed to create Docker cert directory: %w", err)
	}

	// Copy CA certificate for Docker
	localCAPath := filepath.Join(certDir, "ca.crt")
	dockerCAPath := filepath.Join(dockerCertDir, "ca.crt")
	if err := conn.Upload(localCAPath, dockerCAPath); err != nil {
		return fmt.Errorf("failed to copy CA certificate to Docker: %w", err)
	}

	// For containerd/RKE2: /etc/ssl/certs/
	systemCertDir := "/etc/ssl/certs"
	systemCAPath := filepath.Join(systemCertDir, "harbor-ca.crt")
	if err := conn.Upload(localCAPath, systemCAPath); err != nil {
		return fmt.Errorf("failed to copy CA certificate to system: %w", err)
	}

	// Update CA certificates
	conn.RunCommand("update-ca-certificates 2>/dev/null || update-ca-trust extract 2>/dev/null || true")

	logger.Log.Infof("✓ Registry certificates synced to %s", hostname)
	return nil
}
