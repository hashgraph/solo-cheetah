# Solo Cheetah Documentation

Welcome to the Solo Cheetah documentation! This directory contains comprehensive guides to help you get started and master Solo Cheetah.

## 📚 Documentation Index

### Getting Started
- **[GETTING_STARTED.md](./GETTING_STARTED.md)** - Quick start guide for new users
  - Installation
  - Your first pipeline
  - Common use cases
  - Key concepts

### Configuration
- **[CONFIGURATION.md](./CONFIGURATION.md)** - Complete configuration reference
  - Pipeline configuration
  - Scanner settings
  - Processor options
  - Storage backends
  - Best practices

### Architecture
- **[ARCHITECTURE.md](./ARCHITECTURE.md)** - Detailed architecture guide
  - System architecture
  - Core components
  - Data flow
  - File matching system
  - Concurrency model
  - Performance considerations

### Command Line
  - How config hot reload works
  - Setting check intervals
  - Performance considerations
  - Examples

### Command Line
- **[COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)** - CLI reference
  - All available flags
  - Environment variables
  - Signal handling
  - Exit codes

### Operations
- **[TROUBLESHOOTING.md](./TROUBLESHOOTING.md)** - Common issues and solutions
  - Configuration issues
  - Scanner problems
  - Storage errors
  - Performance tuning
  - Debugging techniques

### Development
- **[DEVELOPMENT.md](./DEVELOPMENT.md)** - Developer guide
  - Building from source
  - Running locally
  - Testing and linting
  - Profiling and debugging
  - Docker development
  - Contributing guidelines

## 🚀 Quick Navigation

### I want to...

**Get started quickly**
→ Read [GETTING_STARTED.md](./GETTING_STARTED.md)

**Understand configuration options**
→ Read [CONFIGURATION.md](./CONFIGURATION.md)

**Understand the architecture**
→ Read [ARCHITECTURE.md](./ARCHITECTURE.md)

**Learn about command-line flags**
→ Read [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)

**Configure hot reload**
→ Read [CONFIG_CHECK_INTERVAL.md](../CONFIG_CHECK_INTERVAL.md)

**Fix an issue**
→ Read [TROUBLESHOOTING.md](./TROUBLESHOOTING.md)

**Contribute to development**
→ Read [DEVELOPMENT.md](./DEVELOPMENT.md)

## 📖 Documentation Overview

### For Beginners
1. Start with [GETTING_STARTED.md](./GETTING_STARTED.md)
2. Explore example configurations in `examples/`
3. Refer to [TROUBLESHOOTING.md](./TROUBLESHOOTING.md) if you hit issues

### For Advanced Users
1. Deep dive into [CONFIGURATION.md](./CONFIGURATION.md)
2. Optimize with [CONFIG_CHECK_INTERVAL.md](../CONFIG_CHECK_INTERVAL.md)
3. Master [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)

### For Developers
1. Start with [DEVELOPMENT.md](./DEVELOPMENT.md)
2. Review project structure and build process
3. Follow contributing guidelines

### For Operations Teams
1. Review [TROUBLESHOOTING.md](./TROUBLESHOOTING.md)
2. Set up monitoring and alerting
3. Configure log aggregation

## 🎯 Common Scenarios

### Scenario: Upload logs to S3
1. Read: [GETTING_STARTED.md](./GETTING_STARTED.md) - "Your First Pipeline"
2. Configure: S3 storage in [CONFIGURATION.md](./CONFIGURATION.md)
3. Run: Using flags from [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)

### Scenario: Process real-time streams
1. Read: [GETTING_STARTED.md](./GETTING_STARTED.md) - "Stream Processing"
2. Configure: Sequential matchers in [CONFIGURATION.md](./CONFIGURATION.md)
3. Optimize: Scanner interval for performance

### Scenario: Hot reload in production
1. Read: [CONFIG_CHECK_INTERVAL.md](../CONFIG_CHECK_INTERVAL.md)
2. Set appropriate interval (1m-5m recommended)
3. Monitor logs for reload messages

### Scenario: Troubleshoot upload failures
1. Check: [TROUBLESHOOTING.md](./TROUBLESHOOTING.md) - "Storage Issues"
2. Verify: Credentials and permissions
3. Test: Storage connectivity

## 📝 Configuration Examples

Check the `examples/` directory for ready-to-use configurations:

```
examples/
├── simple-s3.yaml           # Basic S3 upload
├── simple-gcs.yaml          # Basic GCS upload
├── multi-pipeline.yaml      # Multiple pipelines
├── multi-storage.yaml       # Multiple storage backends
├── advanced-matchers.yaml   # Complex file matching
├── production.yaml          # Production-ready config
└── development.yaml         # Development setup
```

## 🔍 Quick Reference

### Essential Commands
```bash
# Start with config
cheetah upload --config config.yaml

# Fast hot reload
cheetah upload --config config.yaml --config-check-interval 10s

# One-time processing
cheetah upload --config config.yaml --poll=false

# Get help
cheetah --help
```

### Essential Configuration
```yaml
pipelines:
  - name: my-pipeline
    enabled: true
    scanner:
      directory: /data
      pattern: "*.log"
      interval: 30s
      batch_size: 100
    processor:
      max_processors: 4
      storage:
        s3:
          enabled: true
          bucket: my-bucket
```

## 🆘 Getting Help

### Self-Help Resources
1. Search this documentation
2. Check [TROUBLESHOOTING.md](./TROUBLESHOOTING.md)
3. Review example configurations
4. Enable debug logging

### Community Support
- 🐛 **Bug Reports**: [GitHub Issues](https://github.com/hashgraph/solo-cheetah/issues)
- 💬 **Questions**: [GitHub Discussions](https://github.com/hashgraph/solo-cheetah/discussions)
- 📖 **Wiki**: [GitHub Wiki](https://github.com/hashgraph/solo-cheetah/wiki)

### When Reporting Issues
Include:
- Cheetah version
- Operating system
- Configuration (sanitize credentials!)
- Full error message
- Steps to reproduce
- Relevant log excerpts

## 📋 Documentation Checklist

Before deploying to production:
- [ ] Read [GETTING_STARTED.md](./GETTING_STARTED.md)
- [ ] Understand [CONFIGURATION.md](./CONFIGURATION.md)
- [ ] Review [COMMAND_LINE_OPTIONS.md](./COMMAND_LINE_OPTIONS.md)
- [ ] Configure hot reload via [CONFIG_CHECK_INTERVAL.md](../CONFIG_CHECK_INTERVAL.md)
- [ ] Bookmark [TROUBLESHOOTING.md](./TROUBLESHOOTING.md)
- [ ] Test with example configurations
- [ ] Set up monitoring and logging
- [ ] Plan for error handling
- [ ] Document your deployment

## 🔄 Documentation Updates

This documentation is actively maintained. Last updated: January 2026

Found an error or have suggestions? Please:
1. Open an issue on GitHub
2. Submit a pull request
3. Start a discussion

## 📄 License

Solo Cheetah is licensed under the Apache License 2.0.
See [LICENSE](../LICENSE) for details.

---

**Happy uploading with Solo Cheetah!** 🚀

