# Verify a Signed Container Image with Notation

> [!NOTE]
> **Are you a developer or publisher looking to sign your own container images?**
> See the [publisher quickstart guide](https://notaryproject.dev/docs/quickstart-guides/quickstart-sign-image-artifact/) instead. This guide is for **users** who want to verify an existing signed image before running `docker pull`.

You do **not** need to run your own OCI registry to use Notation. Follow these minimal steps to verify a publicly signed container image (using Microsoft's `.NET Runtime` image as an example) before pulling it.

## 1. Check for a Notation signature

List the signatures attached to the image by digest:

```bash
notation ls mcr.microsoft.com/dotnet/runtime@sha256:21b0f8ba67bef2f121781d17a8e21956aeaa2d8da8e4b5db0da1ea8f91e2b6a1
```

## 2. Add the publisher's root certificate to your trust store

Download the publisher's root CA certificate, convert it to PEM if needed, and add it to a named trust store:

```bash
curl -fsSL -o msc-root-2022.crt "https://www.microsoft.com/pkiops/certs/Microsoft%20Supply%20Chain%20RSA%20Root%20CA%202022.crt"
openssl x509 -inform DER -in msc-root-2022.crt -out msc-root-2022.pem
notation cert add --type ca --store microsoft-dotnet msc-root-2022.pem
```

## 3. Configure a trust policy

Create a `trustpolicy.json` file telling Notation which publisher identity and trust store to require for `mcr.microsoft.com/dotnet/runtime`:

```json
{
  "version": "1.0",
  "trustPolicies": [
    {
      "name": "mcr-dotnet",
      "registryScopes": [
        "mcr.microsoft.com/dotnet/runtime"
      ],
      "signatureVerification": {
        "level": "strict"
      },
      "trustStores": [
        "ca:microsoft-dotnet"
      ],
      "trustedIdentities": [
        "x509.subject: CN=Microsoft SCD Products RSA Signing,O=Microsoft Corporation,L=Redmond,ST=Washington,C=US"
      ]
    }
  ]
}
```

Import the trust policy:

```bash
notation policy import trustpolicy.json
```

## 4. Verify the image before pulling

Run `notation verify` using the image digest:

```bash
notation verify mcr.microsoft.com/dotnet/runtime@sha256:21b0f8ba67bef2f121781d17a8e21956aeaa2d8da8e4b5db0da1ea8f91e2b6a1
```

### What "good" looks like

When cryptographic verification succeeds, `notation verify` exits with code `0` and prints:

```text
Successfully verified signature for mcr.microsoft.com/dotnet/runtime@sha256:21b0f8ba67bef2f121781d17a8e21956aeaa2d8da8e4b5db0da1ea8f91e2b6a1
```

You can now safely pull and run the verified image by the same digest:

```bash
docker pull mcr.microsoft.com/dotnet/runtime@sha256:21b0f8ba67bef2f121781d17a8e21956aeaa2d8da8e4b5db0da1ea8f91e2b6a1
```

### What failure looks like (ABORT: DO NOT CONTINUE)

If verification fails (for example, an untrusted signer, tampered artifact, missing signature, or no matching trust policy), `notation verify` exits with a non-zero status (`1`) and prints an error such as:

```text
Error: signature verification failed: artifact "mcr.microsoft.com/dotnet/sdk@sha256:1b955f179b02df4f0eb5fadedaa898cbe44d620a64aab52eec72c8e91d1355b5" has no applicable oci trust policy statement. Trust policy applicability for a given artifact is determined by registryScopes. To create a trust policy, see: https://notaryproject.dev/docs/quickstart/#create-a-trust-policy
```

Do **not** pull or run the image if `notation verify` fails.
